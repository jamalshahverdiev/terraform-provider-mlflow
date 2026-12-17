// Package client talks to the REST API of an MLflow server. It knows HTTP,
// MLflow's error format and how to find out what a server is; it knows
// nothing about Terraform, so the provider's acceptance tests can use a
// second client to ask the server what it really holds.
package client

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

// DefaultRequestTimeout is used when a Config sets no timeout: a request
// without one could hang a Terraform run for ever.
const DefaultRequestTimeout = 30 * time.Second

// DefaultMaxRetries is the number of retries the provider configures unless
// told otherwise.
const DefaultMaxRetries = 4

// idleConnTimeout is how long a connection is kept for the next request. It
// has to be shorter than the server keeps it: a request that goes out while
// the server closes the connection gets no answer, and for a write nobody can
// then tell whether it was applied. uvicorn, which MLflow runs on, closes an
// idle connection after 5 seconds, and gunicorn, its alternative, after 2.
// Go's own default is 90.
const idleConnTimeout = time.Second

const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// workspaceHeader selects the workspace of a request on a server that runs
// with workspaces.
const workspaceHeader = "X-MLFLOW-WORKSPACE"

// Config is everything a Client needs to know. Username and Password select
// HTTP Basic authentication and win over Token, as in MLflow's own client.
type Config struct {
	// TrackingURI is the address of the server, with any static prefix.
	TrackingURI string
	Username    string
	Password    string
	// Token is sent as a Bearer token. MLflow's basic-auth app does not
	// accept one; it is for a proxy or a custom authorization function.
	Token string
	// Workspace, when set, is sent with every API call.
	Workspace string
	// Headers are added to every request, for a proxy that asks for them.
	// A User-Agent among them replaces the provider's own.
	Headers map[string]string
	// CACertFile is a PEM bundle that replaces the system's certificate
	// authorities.
	CACertFile string
	// ClientCertFile is a PEM certificate for mutual TLS. Without a
	// ClientKeyFile the same file must also hold the private key, which is
	// how MLflow's own client reads it.
	ClientCertFile     string
	ClientKeyFile      string
	InsecureSkipVerify bool
	// RequestTimeout bounds one attempt of one request.
	RequestTimeout time.Duration
	// MaxRetries is how often a request is sent again after the first
	// attempt. Zero sends every request once.
	MaxRetries int
	// ProviderVersion goes into the User-Agent.
	ProviderVersion string
}

// Client is safe for concurrent use. InWorkspace returns copies that share
// the connection pool and what was learnt about the server.
type Client struct {
	base      *url.URL
	http      *http.Client
	username  string
	password  string
	token     string
	headers   map[string]string
	workspace string
	userAgent string
	retry     retryPolicy
	detection *detection
}

// New validates the configuration and reads the certificate files. It does
// not contact the server.
func New(cfg Config) (*Client, error) {
	base, err := parseTrackingURI(cfg.TrackingURI)
	if err != nil {
		return nil, err
	}
	if (cfg.Username == "") != (cfg.Password == "") {
		return nil, errors.New("username and password must be set together")
	}
	if cfg.MaxRetries < 0 {
		return nil, fmt.Errorf("the number of retries cannot be negative, got %d", cfg.MaxRetries)
	}
	for name := range cfg.Headers {
		if reservedHeader(name) {
			return nil, fmt.Errorf("the header %q is set by the provider and cannot be one of the extra headers", name)
		}
	}
	tlsConfig, err := newTLSConfig(cfg)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig
	transport.IdleConnTimeout = idleConnTimeout

	timeout := cfg.RequestTimeout
	if timeout == 0 {
		timeout = DefaultRequestTimeout
	}
	return &Client{
		base:      base,
		http:      &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: checkRedirect},
		username:  cfg.Username,
		password:  cfg.Password,
		token:     cfg.Token,
		headers:   cfg.Headers,
		workspace: cfg.Workspace,
		userAgent: "terraform-provider-mlflow/" + cfg.ProviderVersion,
		retry:     newRetryPolicy(cfg.MaxRetries),
		detection: &detection{},
	}, nil
}

// InWorkspace returns a client that sends its API calls to another
// workspace. An empty name selects the server's default workspace.
func (c *Client) InWorkspace(name string) *Client {
	other := *c
	other.workspace = name
	return &other
}

// Workspace returns the workspace the client sends its API calls to, empty
// for the server's default.
func (c *Client) Workspace() string {
	return c.workspace
}

// TrackingURI returns the address the client sends its requests to.
func (c *Client) TrackingURI() string {
	return c.base.String()
}

// parseTrackingURI accepts what MLflow's own client accepts as a remote
// tracking URI, minus credentials inside the URL: they would end up in
// every error message and log line that names the address.
//
// No error of this function quotes the value. MLFLOW_TRACKING_URI in a
// shell set up for the mlflow command is often the address of a database
// with its password, and the error ends up on a terminal or in a CI log.
func parseTrackingURI(text string) (*url.URL, error) {
	if text == "" {
		return nil, errors.New("the tracking URI is empty")
	}
	parsed, err := url.Parse(text)
	if err != nil {
		// The cause is left out as well: it quotes the part it could not
		// read, which may be the password.
		return nil, errors.New("the tracking URI is not a URL; it has to look like https://mlflow.example.com " +
			"(the value is not shown, because it may hold a password)")
	}
	switch {
	case parsed.Scheme != schemeHTTP && parsed.Scheme != schemeHTTPS:
		return nil, fmt.Errorf("the tracking URI must start with http:// or https://, and this one %s; "+
			"the provider talks to an MLflow server, not to its database or its files", schemeText(parsed.Scheme))
	case parsed.Host == "":
		return nil, errors.New("the tracking URI names no host")
	case parsed.User != nil:
		return nil, errors.New("the tracking URI must not contain credentials; use username and password")
	case parsed.RawQuery != "" || parsed.Fragment != "":
		return nil, errors.New("the tracking URI must not have a query or a fragment")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	// The escaped form is dropped, so that an address reads the same with
	// and without its trailing slash.
	parsed.RawPath = ""
	return parsed, nil
}

// schemeText names the scheme of a tracking URI that is not http. The
// scheme is the one part of such a value that cannot be a secret.
func schemeText(scheme string) string {
	if scheme == "" {
		return "has no scheme"
	}
	return fmt.Sprintf("starts with %q", scheme+":")
}

// reservedHeaders are the headers the provider or its HTTP transport set
// themselves. As extra headers they would replace the credentials or the
// workspace of every resource (the first two), break the JSON the client
// speaks (Accept, Content-Type), or be dropped without a word by the
// transport, which writes its own (Host, Content-Length).
var reservedHeaders = []string{
	"Authorization", workspaceHeader, "Accept", "Content-Type", "Content-Length", "Host",
}

// ReservedHeaders returns the names that cannot be extra headers, for the
// provider's validation and its docs.
func ReservedHeaders() []string {
	return slices.Clone(reservedHeaders)
}

func reservedHeader(name string) bool {
	return slices.ContainsFunc(reservedHeaders, func(reserved string) bool {
		return strings.EqualFold(reserved, name)
	})
}

func newTLSConfig(cfg Config) (*tls.Config, error) {
	conf := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: cfg.InsecureSkipVerify}
	if cfg.CACertFile != "" {
		bundle, err := os.ReadFile(cfg.CACertFile)
		if err != nil {
			return nil, fmt.Errorf("read the CA certificate file: %w", err)
		}
		conf.RootCAs = x509.NewCertPool()
		if !conf.RootCAs.AppendCertsFromPEM(bundle) {
			return nil, fmt.Errorf("the CA certificate file %q holds no PEM certificate", cfg.CACertFile)
		}
	}
	if cfg.ClientCertFile == "" {
		if cfg.ClientKeyFile != "" {
			return nil, errors.New("a client key file needs a client certificate file")
		}
		return conf, nil
	}
	// One file with the certificate and the key is what MLflow's own client
	// expects in MLFLOW_TRACKING_CLIENT_CERT_PATH.
	keyFile, hint := cfg.ClientKeyFile, ""
	if keyFile == "" {
		keyFile = cfg.ClientCertFile
		hint = " (without a client key file, the certificate file must also hold the private key)"
	}
	pair, err := tls.LoadX509KeyPair(cfg.ClientCertFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load the client certificate%s: %w", hint, err)
	}
	conf.Certificates = []tls.Certificate{pair}
	return conf, nil
}

// maxRedirects is the limit of net/http, which a custom CheckRedirect
// replaces together with the rest of the default policy.
const maxRedirects = 10

// checkRedirect follows a redirect only on the same host, never from https
// to http, and only when the request stays what it was. Anything else is
// handed back as the answer.
//
// The extra headers of an authenticating proxy must not travel to another
// host, and a redirect to a login page is something the user has to hear
// about. And net/http turns a POST, PATCH or DELETE that is redirected with
// 301, 302 or 303 into a GET without a body: followed, the answer to that
// GET would be taken for the answer to a write that never happened.
func checkRedirect(next *http.Request, via []*http.Request) error {
	first := via[0]
	downgrade := first.URL.Scheme == schemeHTTPS && next.URL.Scheme != schemeHTTPS
	if next.URL.Host != first.URL.Host || downgrade || next.Method != first.Method {
		return http.ErrUseLastResponse
	}
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	return nil
}
