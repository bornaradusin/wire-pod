package jdocsserver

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
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/digital-dream-labs/api/go/jdocspb"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
)

const robotESN = "00e20145"
const robotThing = "vic:" + robotESN
const robotIP = "10.0.0.9"

func newCert(t *testing.T, commonName string) *x509.Certificate {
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
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// caller is a request as wire-pod's gRPC server sees it: from an address, with a certificate or without.
func caller(ip string, cert *x509.Certificate) context.Context {
	var state tls.ConnectionState
	if cert != nil {
		state.PeerCertificates = []*x509.Certificate{cert}
	}
	return peer.NewContext(context.Background(), &peer.Peer{
		Addr:     &net.TCPAddr{IP: net.ParseIP(ip), Port: 50000},
		AuthInfo: credentials.TLSInfo{State: state},
	})
}

// setup starts from a clean store with one known robot at robotIP whose factory certificate is remembered.
func setup(t *testing.T) (*JdocServer, *x509.Certificate) {
	t.Helper()
	dir := t.TempDir()
	vars.JdocsDir, vars.JdocsPath, vars.BotInfoPath = dir, dir+"/jdocs.json", dir+"/botSdkInfo.json"
	vars.SessionCertPath, vars.SDKIniPath = dir+"/", dir+"/"
	vars.UpdateBotInfo(func(b *vars.RobotInfoStore) { b.Robots = nil; b.GlobalGUID = "" })
	if err := vars.RecordBot(robotESN, robotIP, "a-guid"); err != nil {
		t.Fatal(err)
	}
	robot := newCert(t, robotESN)
	sum := sha256.Sum256(robot.Raw)
	if err := vars.SetBotCertFP(robotESN, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	return NewJdocsServer(), robot
}

func read(s *JdocServer, ctx context.Context) error {
	_, err := s.ReadDocs(ctx, &jdocspb.ReadDocsReq{Thing: robotThing,
		Items: []*jdocspb.ReadDocsReq_Item{{DocName: "vic.RobotSettings"}}})
	return err
}

func write(s *JdocServer, ctx context.Context, doc string) error {
	_, err := s.WriteDoc(ctx, &jdocspb.WriteDocReq{Thing: robotThing, DocName: doc,
		Doc: &jdocspb.Jdoc{DocVersion: 99, FmtVersion: 1, JsonDoc: `{"master_volume":5}`}})
	return err
}

// The list of keys a robot accepts (vic.AppTokens) can't be written over the network, not even by the robot.
func TestAppTokensCantBeWritten(t *testing.T) {
	s, robot := setup(t)
	for _, ctx := range []context.Context{caller(robotIP, nil), caller(robotIP, robot)} {
		if err := write(s, ctx, "vic.AppTokens"); err == nil {
			t.Fatal("ATTACK SUCCEEDED: vic.AppTokens was written over the network")
		}
	}
	if _, exists := vars.GetJdoc(robotThing, "vic.AppTokens"); exists {
		t.Fatal("ATTACK SUCCEEDED: the written vic.AppTokens was stored")
	}
}

// Robots on other software never show a certificate for their settings: they keep working as before.
func TestSettingsWithoutCertificateStillWorkForOtherRobots(t *testing.T) {
	s, _ := setup(t)
	if err := read(s, caller(robotIP, nil)); err != nil {
		t.Fatalf("reading settings without a certificate was refused: %v", err)
	}
	if err := write(s, caller(robotIP, nil), "vic.RobotSettings"); err != nil {
		t.Fatalf("saving settings without a certificate was refused: %v", err)
	}
}

// The real robot with his own certificate: works, and from then on his settings need it.
func TestSettingsRealRobotWithCertificate(t *testing.T) {
	s, robot := setup(t)
	if err := read(s, caller(robotIP, robot)); err != nil {
		t.Fatalf("the robot was refused his own settings: %v", err)
	}
	if err := write(s, caller(robotIP, robot), "vic.RobotSettings"); err != nil {
		t.Fatalf("the robot could not save his own settings: %v", err)
	}
	if !vars.BotSendsSettingsCert(robotESN) {
		t.Fatal("wire-pod didn't note that the robot shows his certificate for his settings")
	}
}

// Once the robot has shown his certificate for his settings, a caller without one is refused, even from his
// own address: no reading his home location, no changing his volume or time zone.
func TestAttackSettingsWithoutCertificate(t *testing.T) {
	s, robot := setup(t)
	if err := read(s, caller(robotIP, robot)); err != nil { // the real robot, as WallyOS 1.4.6 does
		t.Fatal(err)
	}
	if err := read(s, caller(robotIP, nil)); err == nil {
		t.Fatal("ATTACK SUCCEEDED: settings were read without a certificate")
	}
	if err := write(s, caller(robotIP, nil), "vic.RobotSettings"); err == nil {
		t.Fatal("ATTACK SUCCEEDED: settings were changed without a certificate")
	}
}

// Someone else's certificate carrying the robot's serial, from another address: refused.
func TestAttackSettingsForgedCertificate(t *testing.T) {
	s, _ := setup(t)
	forged := newCert(t, robotESN)
	if err := read(s, caller("10.0.0.66", forged)); err == nil {
		t.Fatal("ATTACK SUCCEEDED: settings were read with a forged certificate")
	}
	if err := write(s, caller("10.0.0.66", forged), "vic.RobotSettings"); err == nil {
		t.Fatal("ATTACK SUCCEEDED: settings were changed with a forged certificate")
	}
}

// A robot's certificate can't be used for another robot's settings.
func TestAttackSettingsOfAnotherRobot(t *testing.T) {
	s, _ := setup(t)
	other := newCert(t, "00aabbcc")
	if err := read(s, caller("10.0.0.66", other)); err == nil {
		t.Fatal("ATTACK SUCCEEDED: another robot's certificate read this robot's settings")
	}
}
