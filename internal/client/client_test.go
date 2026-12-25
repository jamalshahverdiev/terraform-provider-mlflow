package client

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewValidatesTheConfiguration(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		cfg     Config
		wantURI string
		wantErr string
	}{
		{name: "http", cfg: Config{TrackingURI: "http://mlflow.example:5000"}, wantURI: "http://mlflow.example:5000"},
		{name: "https", cfg: Config{TrackingURI: "https://mlflow.example"}, wantURI: "https://mlflow.example"},
		{name: "trailing slash", cfg: Config{TrackingURI: "https://mlflow.example/"}, wantURI: "https://mlflow.example"},
		{
			name: "static prefix with trailing slashes", cfg: Config{TrackingURI: "https://example.com/mlflow///"},
			wantURI: "https://example.com/mlflow",
		},
		{
			name: "an escaped prefix", cfg: Config{TrackingURI: "https://example.com/ml%20flow/"},
			wantURI: "https://example.com/ml%20flow",
		},
		// An address reads the same with and without its trailing slash,
		// also when a slash inside it was written escaped.
		{
			name: "an escaped slash in the prefix", cfg: Config{TrackingURI: "https://example.com/a%2Fb"},
			wantURI: "https://example.com/a/b",
		},
		{
			name: "an escaped slash in the prefix, with a trailing slash", cfg: Config{TrackingURI: "https://example.com/a%2Fb/"},
			wantURI: "https://example.com/a/b",
		},
		{name: "empty", cfg: Config{}, wantErr: "the tracking URI is empty"},
		{name: "no scheme", cfg: Config{TrackingURI: "mlflow.example:5000"}, wantErr: `this one starts with "mlflow.example:"`},
		{name: "a local path", cfg: Config{TrackingURI: "/var/mlruns"}, wantErr: "must start with http:// or https://, and this one has no scheme"},
		{name: "another scheme", cfg: Config{TrackingURI: "databricks://profile"}, wantErr: `this one starts with "databricks:"`},
		{name: "sqlite", cfg: Config{TrackingURI: "sqlite:///mlflow.db"}, wantErr: `this one starts with "sqlite:"`},
		{name: "no host", cfg: Config{TrackingURI: "http:///path"}, wantErr: "names no host"},
		{name: "not a URL", cfg: Config{TrackingURI: "http://[::1"}, wantErr: "the tracking URI is not a URL"},
		{
			name: "credentials in the URL", cfg: Config{TrackingURI: "https://ada:secret@mlflow.example"},
			wantErr: "must not contain credentials",
		},
		{name: "a query", cfg: Config{TrackingURI: "https://mlflow.example/?a=b"}, wantErr: "must not have a query or a fragment"},
		{name: "a fragment", cfg: Config{TrackingURI: "https://mlflow.example/#/experiments"}, wantErr: "must not have a query or a fragment"},
		{
			name: "username without password", cfg: Config{TrackingURI: "http://h", Username: "ada"},
			wantErr: "username and password must be set together",
		},
		{
			name: "password without username", cfg: Config{TrackingURI: "http://h", Password: "x"},
			wantErr: "username and password must be set together",
		},
		{
			name: "negative retries", cfg: Config{TrackingURI: "http://h", MaxRetries: -1},
			wantErr: "the number of retries cannot be negative, got -1",
		},
		{
			name: "Authorization as an extra header", cfg: Config{TrackingURI: "http://h", Headers: map[string]string{"authorization": "x"}},
			wantErr: `the header "authorization" is set by the provider`,
		},
		{
			name:    "the workspace as an extra header",
			cfg:     Config{TrackingURI: "http://h", Headers: map[string]string{"x-mlflow-workspace": "x"}},
			wantErr: `the header "x-mlflow-workspace" is set by the provider`,
		},
		// Headers the client or its transport write themselves. Accepted,
		// they would be replaced or dropped without a word.
		{
			name: "Accept as an extra header", cfg: Config{TrackingURI: "http://h", Headers: map[string]string{"accept": "text/plain"}},
			wantErr: `the header "accept" is set by the provider`,
		},
		{
			name:    "Content-Type as an extra header",
			cfg:     Config{TrackingURI: "http://h", Headers: map[string]string{"Content-Type": "text/plain"}},
			wantErr: `the header "Content-Type" is set by the provider`,
		},
		{
			name:    "Content-Length as an extra header",
			cfg:     Config{TrackingURI: "http://h", Headers: map[string]string{"CONTENT-LENGTH": "3"}},
			wantErr: `the header "CONTENT-LENGTH" is set by the provider`,
		},
		{
			name: "Host as an extra header", cfg: Config{TrackingURI: "http://h", Headers: map[string]string{"Host": "other"}},
			wantErr: `the header "Host" is set by the provider`,
		},
		{
			name:    "a User-Agent and a cookie as extra headers",
			cfg:     Config{TrackingURI: "http://h", Headers: map[string]string{"User-Agent": "mine", "Cookie": "a=b"}},
			wantURI: "http://h",
		},
		{
			name: "a key without a certificate", cfg: Config{TrackingURI: "https://h", ClientKeyFile: "key.pem"},
			wantErr: "a client key file needs a client certificate file",
		},
		{
			name: "a CA file that does not exist", cfg: Config{TrackingURI: "https://h", CACertFile: "testdata/no-such-ca.pem"},
			wantErr: "read the CA certificate file: open testdata/no-such-ca.pem",
		},
		{
			name: "a CA file without a certificate", cfg: Config{TrackingURI: "https://h", CACertFile: "testdata/forbidden.txt"},
			wantErr: `the CA certificate file "testdata/forbidden.txt" holds no PEM certificate`,
		},
		{
			name: "a client certificate that does not exist", cfg: Config{TrackingURI: "https://h", ClientCertFile: "testdata/no-such.pem"},
			wantErr: "load the client certificate (without a client key file, the certificate file must also hold the private key)",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, err := New(tc.cfg)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("New() error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("New() = %v", err)
			}
			if got := c.TrackingURI(); got != tc.wantURI {
				t.Errorf("TrackingURI() = %q, want %q", got, tc.wantURI)
			}
		})
	}
}

// TestTrackingURIErrorsDoNotQuoteTheValue: MLFLOW_TRACKING_URI in a shell
// set up for the mlflow command is often the address of the tracking
// database, with its password. Whatever is wrong with the value, the error
// must not print it.
func TestTrackingURIErrorsDoNotQuoteTheValue(t *testing.T) {
	t.Parallel()
	const secret = "s3cr3t"
	tests := []struct {
		name, uri string
		wantErr   string
	}{
		{"a database", "postgresql://mlflow:s3cr3t-db-pass@db:5432/mlflow", `this one starts with "postgresql:"`},
		{"a database without a host", "mysql://mlflow:s3cr3t@/mlflow", `this one starts with "mysql:"`},
		{"an escape that is none in the password", "http://user:s3cr3t%ZZ@host", "the tracking URI is not a URL"},
		{"the password where the port belongs", "http://user:s3cr3t", "the tracking URI is not a URL"},
		{"a space in the password", "http://user:s3cr3t pass@host", "the tracking URI is not a URL"},
		{"credentials and no host", "http://user:s3cr3t@", "names no host"},
		{"credentials", "https://user:s3cr3t@mlflow.example", "must not contain credentials"},
		{"a token in the query", "https://mlflow.example/?token=s3cr3t", "must not have a query or a fragment"},
		{"a token in the fragment", "https://mlflow.example/#s3cr3t", "must not have a query or a fragment"},
		{"no scheme, credentials first", "user:s3cr3t@mlflow.example", `this one starts with "user:"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(tc.uri, secret) {
				t.Fatalf("the case %q holds no secret; it proves nothing", tc.uri)
			}
			_, err := New(Config{TrackingURI: tc.uri})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("New() = %v, want an error with %q", err, tc.wantErr)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the error prints the secret of the tracking URI: %v", err)
			}
		})
	}
}

func TestNewDefaults(t *testing.T) {
	t.Parallel()
	c, err := New(Config{TrackingURI: "http://h", ProviderVersion: "1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	if c.http.Timeout != DefaultRequestTimeout {
		t.Errorf("timeout = %s, want %s: a request without a timeout can hang a run", c.http.Timeout, DefaultRequestTimeout)
	}
	if c.retry.max != 0 {
		t.Errorf("retries = %d, want the zero that was configured", c.retry.max)
	}
	if c.userAgent != "terraform-provider-mlflow/1.2.3" {
		t.Errorf("User-Agent = %q", c.userAgent)
	}
	transport, ok := c.http.Transport.(*http.Transport)
	if !ok || transport.TLSClientConfig == nil {
		t.Fatalf("the transport is %T without a TLS configuration", c.http.Transport)
	}
	// Spelt out, not compared with a constant of the package: 0x0303 is
	// TLS 1.2, the oldest version without known breaks.
	if transport.TLSClientConfig.MinVersion != 0x0303 || transport.TLSClientConfig.InsecureSkipVerify {
		t.Errorf("TLS: MinVersion = %#x, InsecureSkipVerify = %t; want TLS 1.2 and verification",
			transport.TLSClientConfig.MinVersion, transport.TLSClientConfig.InsecureSkipVerify)
	}

	custom, err := New(Config{TrackingURI: "http://h", RequestTimeout: 3 * time.Second, MaxRetries: 7})
	if err != nil {
		t.Fatal(err)
	}
	if custom.http.Timeout != 3*time.Second || custom.retry.max != 7 {
		t.Errorf("timeout = %s, retries = %d; want 3s and 7", custom.http.Timeout, custom.retry.max)
	}
}

// TestAnIdleConnectionIsNotUsedAgain: MLflow's web server closes a connection
// that was idle for 5 seconds, or for 2 with gunicorn, and a write that is sent
// at that moment is lost without an answer. The client therefore has to let go
// of a connection first, and still use one for requests that follow each other.
func TestAnIdleConnectionIsNotUsedAgain(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "3.18.1")
	}))
	t.Cleanup(server.Close)
	c, err := New(Config{TrackingURI: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	// request says whether the connection of an earlier request was used.
	request := func() (reused bool) {
		t.Helper()
		trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused }}
		req, err := http.NewRequestWithContext(httptrace.WithClientTrace(t.Context(), trace),
			http.MethodDelete, server.URL, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			t.Fatal(err)
		}
		return reused
	}

	request()
	start := time.Now()
	// On a machine that stood still meanwhile the question has no answer.
	if reused := request(); !reused && time.Since(start) < time.Second/2 {
		t.Error("a request right after another one opened a connection of its own")
	}
	// Spelt out, not compared with the constant: well below the 2 seconds.
	time.Sleep(1500 * time.Millisecond)
	if request() {
		t.Error("a connection that was idle for 1.5 seconds was used again: the server may be closing it")
	}
}

// TestNewInstallsTheRealRetryPolicy: the other tests replace the sleep, and
// some the jitter, so only this one sees what a provider gets.
func TestNewInstallsTheRealRetryPolicy(t *testing.T) {
	t.Parallel()
	c, err := New(Config{TrackingURI: "http://h", MaxRetries: DefaultMaxRetries})
	if err != nil {
		t.Fatal(err)
	}
	if c.retry.base != 500*time.Millisecond {
		t.Errorf("the first pause = %s, want 500ms", c.retry.base)
	}
	if c.retry.sleep == nil || c.retry.jitter == nil {
		t.Fatal("the policy lacks its sleep or its jitter")
	}
	// A jitter that returned its argument would send the parallel
	// operations of a run back to a busy server in step.
	different := map[time.Duration]bool{}
	for range 50 {
		wait := c.retry.jitter(8 * time.Second)
		if wait < 4*time.Second || wait > 8*time.Second {
			t.Fatalf("jitter(8s) = %s, want between 4s and 8s", wait)
		}
		different[wait] = true
	}
	if len(different) < 25 {
		t.Errorf("50 draws gave only %d different waits; the policy does not spread its pauses", len(different))
	}
	// A sleep that returned at once would turn the retries into a burst.
	started := time.Now()
	if err := c.retry.sleep(t.Context(), 40*time.Millisecond); err != nil {
		t.Fatalf("sleep() = %v", err)
	}
	if elapsed := time.Since(started); elapsed < 40*time.Millisecond {
		t.Errorf("sleep(40ms) returned after %s", elapsed)
	}
	if got := c.retry.wait(3, nil); got < 2*time.Second || got > 4*time.Second {
		t.Errorf("wait(3) = %s, want between half and all of the backoff of 4s", got)
	}
}

// pki is a certificate authority with one server and one client
// certificate, written as PEM files the way a user would have them.
type pki struct {
	caFile       string
	clientCert   string
	clientKey    string
	clientBundle string // certificate and key in one file
	serverConfig *tls.Config
}

func newPKI(t *testing.T) pki {
	t.Helper()
	dir := t.TempDir()
	caKey, caCert, caPEM := newCertificate(t, "test CA", nil, nil)
	serverPEM, serverKeyPEM := newLeaf(t, "server", caCert, caKey)
	clientPEM, clientKeyPEM := newLeaf(t, "client", caCert, caKey)

	write := func(name string, parts ...[]byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(strings.Join(toStrings(parts), "")), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	serverPair, err := tls.X509KeyPair(serverPEM, serverKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	clients := x509.NewCertPool()
	clients.AppendCertsFromPEM(caPEM)
	return pki{
		caFile:       write("ca.pem", caPEM),
		clientCert:   write("client.pem", clientPEM),
		clientKey:    write("client-key.pem", clientKeyPEM),
		clientBundle: write("client-bundle.pem", clientPEM, clientKeyPEM),
		serverConfig: &tls.Config{
			Certificates: []tls.Certificate{serverPair},
			ClientCAs:    clients,
			MinVersion:   tls.VersionTLS12,
		},
	}
}

func toStrings(parts [][]byte) []string {
	out := make([]string, len(parts))
	for i, part := range parts {
		out[i] = string(part)
	}
	return out
}

// newLeaf returns a certificate signed by the authority and its key, both
// as PEM.
func newLeaf(t *testing.T, name string, ca *x509.Certificate, caKey *ecdsa.PrivateKey) (certPEM, keyPEM []byte) {
	t.Helper()
	key, _, certPEM := newCertificate(t, name, ca, caKey)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return certPEM, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

// newCertificate makes a certificate signed by the parent, or a
// self-signed authority when there is none.
func newCertificate(t *testing.T, name string, parent *x509.Certificate, parentKey *ecdsa.PrivateKey) (
	*ecdsa.PrivateKey, *x509.Certificate, []byte,
) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		// A test server listens on the IPv4 loopback, and on the IPv6 one
		// when the machine has no port left on the first.
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	signer, signerKey := template, key
	if parent == nil {
		template.IsCA = true
		template.BasicConstraintsValid = true
		template.KeyUsage |= x509.KeyUsageCertSign
	} else {
		signer, signerKey = parent, parentKey
	}
	der, err := x509.CreateCertificate(rand.Reader, template, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return key, cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// newTLSServer answers with the common name of the client certificate, or
// "anonymous" when the client showed none.
func newTLSServer(t *testing.T, config *tls.Config) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := "anonymous"
		if len(r.TLS.PeerCertificates) > 0 {
			name = r.TLS.PeerCertificates[0].Subject.CommonName
		}
		_, _ = io.WriteString(w, name)
	}))
	server.TLS = config
	// The handshake failures these tests provoke are expected; they do not
	// belong in the test output.
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func TestTLS(t *testing.T) {
	t.Parallel()
	keys := newPKI(t)
	optional := keys.serverConfig.Clone()
	optional.ClientAuth = tls.VerifyClientCertIfGiven
	required := keys.serverConfig.Clone()
	required.ClientAuth = tls.RequireAndVerifyClientCert
	anyClient := newTLSServer(t, optional)
	mutual := newTLSServer(t, required)

	tests := []struct {
		name    string
		server  *httptest.Server
		edit    func(*Config)
		want    string // the answer of the server
		wantErr string
	}{
		{
			name: "the server's authority is not trusted", server: anyClient,
			edit:    func(*Config) {},
			wantErr: "certificate signed by unknown authority",
		},
		{
			name: "trusted through the CA file", server: anyClient,
			edit: func(c *Config) { c.CACertFile = keys.caFile },
			want: "anonymous",
		},
		{
			name: "verification switched off", server: anyClient,
			edit: func(c *Config) { c.InsecureSkipVerify = true },
			want: "anonymous",
		},
		{
			name: "a client certificate with its key file", server: mutual,
			edit: func(c *Config) {
				c.CACertFile, c.ClientCertFile, c.ClientKeyFile = keys.caFile, keys.clientCert, keys.clientKey
			},
			want: "client",
		},
		{
			name: "certificate and key in one file", server: mutual,
			edit: func(c *Config) { c.CACertFile, c.ClientCertFile = keys.caFile, keys.clientBundle },
			want: "client",
		},
		{
			name: "no client certificate where the server demands one", server: mutual,
			edit:    func(c *Config) { c.CACertFile = keys.caFile },
			wantErr: "certificate required",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, _ := newTestClient(t, tc.server.URL, tc.edit, func(c *Config) { c.MaxRetries = 0 })
			answer, err := c.do(t.Context(), request{method: "GET", path: "/version"})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("do() = %v, want an error with %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("do() = %v", err)
			}
			if string(answer.body) != tc.want {
				t.Errorf("the server saw the client as %q, want %q", answer.body, tc.want)
			}
		})
	}

	t.Run("a certificate file without a key and no key file", func(t *testing.T) {
		t.Parallel()
		_, err := New(Config{TrackingURI: mutual.URL, ClientCertFile: keys.clientCert})
		if err == nil || !strings.Contains(err.Error(), "the certificate file must also hold the private key") {
			t.Errorf("New() = %v", err)
		}
	})
	t.Run("a key that belongs to another certificate", func(t *testing.T) {
		t.Parallel()
		other := newPKI(t)
		_, err := New(Config{TrackingURI: mutual.URL, ClientCertFile: keys.clientCert, ClientKeyFile: other.clientKey})
		if err == nil || !strings.Contains(err.Error(), "load the client certificate: ") {
			t.Errorf("New() = %v", err)
		}
	})
}
