package cli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

// ---------------------------------------------------------------------------
// Helpers for tests of the CA file setting
// ---------------------------------------------------------------------------

// testCA is a generated certificate authority.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

// newTestCA generates a self-signed CA certificate with the given name.
func newTestCA(t *testing.T, name string) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create CA certificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse CA certificate: %v", err)
	}
	return &testCA{
		cert: cert,
		key:  key,
		pem:  pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
	}
}

// issueServerCert returns a server certificate for dnsName signed by the CA.
func (ca *testCA) issueServerCert(t *testing.T, dnsName string) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate server key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: dnsName},
		DNSNames:     []string{dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatalf("create server certificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse server certificate: %v", err)
	}
	return cert
}

// writeTestFile writes content to dir/name and returns the path.
func writeTestFile(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// setupCATestEnv gives a test its own config directory, named by the
// prefixed CONFIG_DIR variable, with an empty config.toml, and clears every
// environment variable the CLI's settings are read from. It returns the
// config directory.
func setupCATestEnv(t *testing.T) string {
	t.Helper()

	savedPrefix := TokenPrefix
	TokenPrefix = "catest"
	t.Cleanup(func() { TokenPrefix = savedPrefix })

	configDir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CATEST_CONFIG_DIR", configDir)
	for _, name := range []string{"ENDPOINT_URL", "API_KEY", "USER_ID", "CA_FILE"} {
		t.Setenv(name, "")
		t.Setenv("CATEST_"+name, "")
	}
	writeTestFile(t, configDir, "config.toml", []byte(configTemplate))
	return configDir
}

// tlsTestServer is an httptest TLS server that counts the connections it
// accepts and records the requests that reach its handler.
type tlsTestServer struct {
	*httptest.Server
	// caFile is a PEM file holding the server's certificate.
	caFile string

	conns atomic.Int32
	mu    sync.Mutex
	auth  []string
	paths []string
}

// startTLSTestServer starts a TLS server in front of handler.
func startTLSTestServer(t *testing.T, handler http.Handler) *tlsTestServer {
	t.Helper()
	s := &tlsTestServer{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		s.paths = append(s.paths, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			s.conns.Add(1)
		}
	}
	// A refused handshake is expected in these tests; keep it out of the output.
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.StartTLS()
	t.Cleanup(s.Close)

	s.caFile = writeTestFile(t, t.TempDir(), "ca.pem",
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}))
	return s
}

// requests returns the "METHOD path" of every request that reached the handler.
func (s *tlsTestServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

// authHeaders returns the Authorization header of every request that reached
// the handler.
func (s *tlsTestServer) authHeaders() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.auth...)
}

// runCLITree runs args on the real root command with the built-in command
// groups, as the akc binary registers them, plus the extra commands. As the
// binary does, it prints the error envelope for an error. It returns what
// was written to stdout and stderr and the error of Execute.
func runCLITree(t *testing.T, extra []*cobra.Command, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := RootCommand()
	root.AddCommand(
		NewLoginCmd(),
		NewUserCmd(),
		NewKeysCmd(),
		NewTokensCmd(),
		NewOrgsCmd(),
		NewAdminCmd(),
	)
	root.AddCommand(extra...)
	root.SetArgs(args)
	stdout, stderr = captureStdoutAndStderr(t, func() {
		err = root.Execute()
		if err != nil {
			PrintError(err)
		}
	})
	return stdout, stderr, err
}

// ---------------------------------------------------------------------------
// The trust pool
// ---------------------------------------------------------------------------

// TestBuildTrustPool_AddsEveryCAOfTheFileToTheBase verifies that the pool
// trusts the authorities of the base and every certificate of the CA file,
// that text around the PEM blocks is skipped, and that the base is left as
// it was.
func TestBuildTrustPool_AddsEveryCAOfTheFileToTheBase(t *testing.T) {
	const host = "server.test"
	caA, caB, caC, caD := newTestCA(t, "A"), newTestCA(t, "B"), newTestCA(t, "C"), newTestCA(t, "D")

	base := x509.NewCertPool()
	base.AddCert(caA.cert)

	var content []byte
	content = append(content, "certificates of the fleet\n\n"...)
	content = append(content, caB.pem...)
	content = append(content, "\n# the second authority\n"...)
	content = append(content, caC.pem...)
	content = append(content, "\nend of file\n"...)
	file := writeTestFile(t, t.TempDir(), "bc.pem", content)

	pool, err := buildTrustPool(base, file)
	if err != nil {
		t.Fatalf("buildTrustPool returned error: %v", err)
	}
	if pool == nil {
		t.Fatal("buildTrustPool returned no pool")
	}

	verify := func(roots *x509.CertPool, ca *testCA) error {
		_, err := ca.issueServerCert(t, host).Verify(x509.VerifyOptions{Roots: roots, DNSName: host})
		return err
	}

	for _, ca := range []*testCA{caA, caB, caC} {
		if err := verify(pool, ca); err != nil {
			t.Errorf("a certificate signed by %s does not verify with the pool: %v", ca.cert.Subject.CommonName, err)
		}
	}
	if err := verify(pool, caD); err == nil {
		t.Error("a certificate signed by a CA that is in neither the base nor the file verifies with the pool")
	}
	if err := verify(base, caB); err == nil {
		t.Error("building the pool added the file's certificates to the base pool")
	}
	if err := verify(base, caA); err != nil {
		t.Errorf("the base pool no longer verifies its own authority: %v", err)
	}
}
