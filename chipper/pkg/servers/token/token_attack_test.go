package tokenserver

// Security tests for robot authentication on the token server.
//
// Background: wire-pod's chipper TLS listener uses tls.RequestClientCert — it asks a connecting robot
// for its certificate but never requires or verifies it. Before the certificate-pinning fix,
// claimedThing() trusted whatever CommonName was on the presented certificate, or, with none, trusted
// any connection from a known robot's IP, and RefreshToken() added no further check. A device already
// on the LAN could therefore mint a login token for someone else's robot.
//
// These tests stand up the real TokenServer over a loopback TLS listener configured exactly like
// production and play an attacker that is NOT the robot but knows its serial number. The robot's real
// certificate is pinned first (as happens the first time the real robot connects or is paired); the
// attacker then tries to get a token for it.
//
// Run on the build box:  go test ./pkg/servers/token/ -run 'Attack|Legit|ReTrust|FirstConnect' -v

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"testing"
	"time"

	"github.com/digital-dream-labs/api/go/tokenpb"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

const victimESN = "00e20145" // the robot the attacker wants to take over

// selfSigned makes a throwaway certificate with the given CommonName. Each call uses a fresh key, so
// two certs with the same CommonName have different fingerprints — exactly an impersonation attempt.
func selfSigned(t *testing.T, commonName string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: tmpl}
}

func fingerprint(cert tls.Certificate) string {
	sum := sha256.Sum256(cert.Certificate[0])
	return hex.EncodeToString(sum[:])
}

// setup points vars at a throwaway directory, records the victim robot at botIP, optionally pins a
// certificate for it (as if the real robot had connected before), starts the real TokenServer, and
// returns the address to dial.
func setup(t *testing.T, botIP string, pinned *tls.Certificate) string {
	t.Helper()
	dir := t.TempDir()
	vars.JdocsDir = dir
	vars.JdocsPath = dir + "/jdocs.json"
	vars.BotInfoPath = dir + "/botSdkInfo.json"
	vars.SessionCertPath = dir + "/"
	vars.SDKIniPath = dir + "/"
	os.MkdirAll(dir, 0o700)
	// vars keeps bot info in a package global; clear it so each test starts fresh.
	vars.UpdateBotInfo(func(b *vars.RobotInfoStore) { b.Robots = nil; b.GlobalGUID = "" })
	if err := vars.RecordBot(victimESN, botIP, "an-old-guid"); err != nil {
		t.Fatal(err)
	}
	if pinned != nil {
		if err := vars.SetBotCertFP(victimESN, fingerprint(*pinned)); err != nil {
			t.Fatal(err)
		}
	}

	serverCert := selfSigned(t, "escapepod.local")
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	creds := credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.RequestClientCert, // the production setting: request, do not verify
	})
	srv := grpc.NewServer(grpc.Creds(creds))
	tokenpb.RegisterTokenServer(srv, NewTokenServer())
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)
	return lis.Addr().String()
}

// dialAs connects presenting the given client certificate (or none) and asks for a fresh token.
func dialAs(t *testing.T, addr string, clientCert *tls.Certificate) (*tokenpb.RefreshTokenResponse, error) {
	t.Helper()
	tlsConf := &tls.Config{InsecureSkipVerify: true, ServerName: "escapepod.local"}
	if clientCert != nil {
		tlsConf.Certificates = []tls.Certificate{*clientCert}
	}
	conn, err := grpc.Dial(addr, grpc.WithTransportCredentials(credentials.NewTLS(tlsConf)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return tokenpb.NewTokenClient(conn).RefreshToken(ctx, &tokenpb.RefreshTokenRequest{})
}

func gotToken(resp *tokenpb.RefreshTokenResponse) bool {
	return resp.GetData().GetToken() != ""
}

// --- attacks: these MUST be blocked after the fix ---

// The robot's certificate is pinned. The attacker, from a different address, forges a certificate
// carrying the robot's serial number.
func TestAttackForgedCertificate(t *testing.T) {
	legit := selfSigned(t, victimESN)
	addr := setup(t, "10.0.0.9", &legit) // robot lives at a different address than the attacker
	forged := selfSigned(t, victimESN)   // same serial, different key => different certificate
	resp, err := dialAs(t, addr, &forged)
	if err == nil && gotToken(resp) {
		t.Fatalf("ATTACK SUCCEEDED: forged certificate got a token for %s (len %d)",
			victimESN, len(resp.GetData().GetToken()))
	}
	t.Logf("forged certificate correctly rejected: %v", err)
}

// The robot's certificate is pinned. The attacker sends NO certificate and relies on being at the
// robot's IP (e.g. after taking its DHCP lease while it is off).
func TestAttackNoCertificate(t *testing.T) {
	legit := selfSigned(t, victimESN)
	addr := setup(t, "127.0.0.1", &legit) // robot's recorded IP == attacker's loopback: worst case
	resp, err := dialAs(t, addr, nil)
	if err == nil && gotToken(resp) {
		t.Fatalf("ATTACK SUCCEEDED: no certificate, trusted by IP, got a token for %s (len %d)",
			victimESN, len(resp.GetData().GetToken()))
	}
	t.Logf("missing certificate correctly rejected: %v", err)
}

// --- the easy path must keep working ---

// A brand-new robot (nothing pinned yet) connects: trust on first use lets it straight in.
func TestFirstConnectIsAutomatic(t *testing.T) {
	addr := setup(t, "10.0.0.9", nil) // never pinned
	robot := selfSigned(t, victimESN)
	resp, err := dialAs(t, addr, &robot)
	if err != nil || !gotToken(resp) {
		t.Fatalf("first connection should be automatic, but was refused: %v", err)
	}
	if fp := vars.GetBotCertFP(victimESN); fp != fingerprint(robot) {
		t.Fatalf("first connection should have remembered the robot's certificate")
	}
}

// The real robot reconnects with the same certificate it was pinned with: fine.
func TestLegitRobotStillWorks(t *testing.T) {
	legit := selfSigned(t, victimESN)
	addr := setup(t, "10.0.0.9", &legit)
	resp, err := dialAs(t, addr, &legit)
	if err != nil || !gotToken(resp) {
		t.Fatalf("the real robot was refused with its own certificate: %v", err)
	}
}

// After a factory reset the robot has a new certificate but the same address: accept and re-remember.
func TestReTrustAfterReset(t *testing.T) {
	old := selfSigned(t, victimESN)
	addr := setup(t, "127.0.0.1", &old) // robot's usual address == where it reconnects from
	fresh := selfSigned(t, victimESN)
	resp, err := dialAs(t, addr, &fresh)
	if err != nil || !gotToken(resp) {
		t.Fatalf("a reset robot at its usual address should be re-trusted, but was refused: %v", err)
	}
	if fp := vars.GetBotCertFP(victimESN); fp != fingerprint(fresh) {
		t.Fatalf("re-trust should have remembered the new certificate")
	}
}

// Pairing (AssociatePrimaryUser) hands out a token too: a forged certificate must not get one that way either.
func TestAttackPairingForgedCertificate(t *testing.T) {
	legit := selfSigned(t, victimESN)
	addr := setup(t, "10.0.0.9", &legit)
	forged := selfSigned(t, victimESN)
	tlsConf := &tls.Config{InsecureSkipVerify: true, ServerName: "escapepod.local", Certificates: []tls.Certificate{forged}}
	conn, err := grpc.Dial(addr, grpc.WithTransportCredentials(credentials.NewTLS(tlsConf)))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := tokenpb.NewTokenClient(conn).AssociatePrimaryUser(ctx, &tokenpb.AssociatePrimaryUserRequest{SessionCertificate: sessionCertPEM(t)})
	if err == nil && resp.GetData().GetToken() != "" {
		t.Fatalf("ATTACK SUCCEEDED: pairing with a forged certificate got a token for %s", victimESN)
	}
	if fp := vars.GetBotCertFP(victimESN); fp != fingerprint(legit) {
		t.Fatalf("pairing with a forged certificate replaced the remembered one")
	}
	t.Logf("pairing with a forged certificate correctly rejected: %v", err)
}

// sessionCertPEM makes a pairing certificate that passes wire-pod's own checks (issuer named like a robot), so
// a pairing attempt is refused only because of the robot's certificate, not because of a malformed request.
func sessionCertPEM(t *testing.T) []byte {
	t.Helper()
	c := selfSigned(t, "Vector-A1B2")
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Certificate[0]})
}
