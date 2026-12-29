package alarmrobot

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDiscoverRobotNamesUsesCertificateThenSDKProfile(t *testing.T) {
	dir := t.TempDir()
	config := "[00ab0001]\nname = Profile One\n[00ab0002]\nname = Profile Two\n"
	if err := os.WriteFile(filepath.Join(dir, "sdk_config.ini"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "Certificate One"},
		NotBefore:    time.Unix(0, 0),
		NotAfter:     time.Unix(100, 0),
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "00ab0001"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	names := discoverRobotNames(dir, dir)
	if names["00ab0001"] != "Certificate One" || names["00ab0002"] != "Profile Two" {
		t.Fatalf("unexpected name fallbacks: %v", names)
	}
}
