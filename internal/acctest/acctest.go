package acctest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	testingacctest "github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/provider"
)

// ProviderFactories runs the provider of this working tree inside the test
// process, so the tests exercise the code as it is and need no build.
func ProviderFactories() map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"mlflow": providerserver.NewProtocol6WithError(provider.New("acctest")()),
	}
}

// tb is what the rules of this package need of a *testing.T. The tests of
// the rules hand in a stand-in and see whether a test would have run, been
// skipped or failed.
type tb interface {
	Helper()
	Context() context.Context
	Skip(args ...any)
	Fatal(args ...any)
}

// environment reads a variable: os.Getenv in a real run.
type environment func(name string) string

// Enabled reports whether this is a run of the acceptance tests.
func Enabled() bool {
	return enabled(os.Getenv)
}

func enabled(getenv environment) bool {
	return getenv(envEnabled) != ""
}

// DeclaredLane returns the declaration of the run and fails the test when
// there is none. Call it only where Enabled is true.
func DeclaredLane(t *testing.T) Lane {
	t.Helper()
	return declaredLane(t, os.Getenv)
}

func declaredLane(t tb, getenv environment) Lane {
	t.Helper()
	lane, err := readLane(getenv)
	if err != nil {
		t.Fatal("the lane is not declared: " + err.Error())
	}
	return lane
}

// Target is a test server a test may use.
type Target struct {
	Server Server
	// URL is the tracking URI of the server.
	URL string
	// Declared is what the server has to be by the lane's declaration.
	Declared capability.ServerInfo
}

// Use returns the server for a test. Outside a run of the acceptance tests,
// and in a lane that does not have the server, the test is skipped. In a
// lane that declares the server, the test fails when the server has no
// address, does not answer or is not what its name promises.
func Use(t *testing.T, server Server) Target {
	t.Helper()
	return use(t, os.Getenv, verify, server)
}

// use is Use with its surroundings handed in: the environment and the
// question asked of the server.
func use(t tb, getenv environment, check func(context.Context, Server, string) error, server Server) Target {
	t.Helper()
	target, decision, reason := findTarget(t.Context(), getenv, check, server)
	settle(t, decision, reason)
	return target
}

// findTarget decides whether a test for a server runs, and against what.
func findTarget(
	ctx context.Context, getenv environment, check func(context.Context, Server, string) error, server Server,
) (Target, verdict, string) {
	lane, laneErr := readLane(getenv)
	if decision, reason := useServer(enabled(getenv), lane, laneErr, server); decision != run {
		return Target{}, decision, reason
	}
	address := strings.TrimRight(getenv(server.urlVariable()), "/")
	if address == "" {
		return Target{}, fail, fmt.Sprintf("the lane declares the server %q, but %s is not set; hack/testacc.sh sets it",
			server, server.urlVariable())
	}
	if err := check(ctx, server, address); err != nil {
		return Target{}, fail, fmt.Sprintf("the lane declares the server %q at %s: %v", server, address, err)
	}
	return Target{Server: server, URL: address, Declared: lane.declared(server)}, run, ""
}

// settle makes the test do what was decided about it.
func settle(t tb, decision verdict, reason string) {
	t.Helper()
	switch decision {
	case skip:
		t.Skip(reason)
	case fail:
		t.Fatal(reason)
	}
}

// Requires skips the test when the release of the lane is older than a
// feature, and fails it when the test asks for a feature the server cannot
// have. See useFeature for why the server itself is not asked.
func Requires(t *testing.T, target Target, features ...capability.Feature) {
	t.Helper()
	requires(t, os.Getenv, target, features...)
}

func requires(t tb, getenv environment, target Target, features ...capability.Feature) {
	t.Helper()
	lane := declaredLane(t, getenv)
	for _, feature := range features {
		decision, reason := useFeature(lane, target.Server, feature)
		settle(t, decision, reason)
	}
}

// errNotWhatItClaims marks a server that answers and is not what its name
// promises.
var errNotWhatItClaims = errors.New("the server is not what its name promises")

// verify asks the server with plain HTTP, on purpose without the client
// under test, whether it is what its name promises.
func verify(ctx context.Context, server Server, address string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	status, _, err := get(ctx, address+"/health", false)
	if err != nil {
		return fmt.Errorf("GET /health: %w; is the server running? (make server-up)", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("GET /health: status %d; is the server running? (make server-up)", status)
	}
	// Without credentials a server with the auth app refuses, and one
	// without it answers.
	status, _, err = get(ctx, address+"/version", false)
	if err != nil {
		return fmt.Errorf("GET /version: %w", err)
	}
	if wantStatus := statusWithoutCredentials(server); status != wantStatus {
		return fmt.Errorf("%w: GET /version without credentials is answered with %d, want %d (auth app: %t)",
			errNotWhatItClaims, status, wantStatus, server.HasAuth())
	}
	status, body, err := get(ctx, address+"/api/3.0/mlflow/server-info", server.HasAuth())
	if err != nil {
		return fmt.Errorf("GET server-info: %w", err)
	}
	var info struct {
		WorkspacesEnabled *bool `json:"workspaces_enabled"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &info) != nil || info.WorkspacesEnabled == nil {
		return fmt.Errorf("GET server-info: status %d and no workspaces_enabled in %q", status, body)
	}
	if *info.WorkspacesEnabled != server.HasWorkspaces() {
		return fmt.Errorf("%w: it reports workspaces_enabled = %t", errNotWhatItClaims, *info.WorkspacesEnabled)
	}
	if server.EnforcesLimits() {
		return verifyLimits(ctx, server, address)
	}
	return nil
}

// tooLongName is one character more than the column of an experiment's
// name holds. MLflow's own validation lets it pass.
var tooLongName = strings.Repeat("n", 257)

// verifyLimits asks a server whose name promises a strict database to
// store a name that does not fit. No answer of the server says what
// database it keeps its data in; this is where the databases differ, and
// what the tests that run only against this server are about. On a server
// that keeps the promise nothing is stored.
func verifyLimits(ctx context.Context, server Server, address string) error {
	body, err := json.Marshal(map[string]string{"name": tooLongName})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address+"/api/2.0/mlflow/experiments/create",
		bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if server.HasAuth() {
		request.SetBasicAuth(AdminUsername, AdminPassword)
	}
	response, err := plainHTTP.Do(request)
	if err != nil {
		return fmt.Errorf("POST experiments/create: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return fmt.Errorf("POST experiments/create: %w", err)
	}
	var refusal struct {
		Code string `json:"error_code"`
	}
	if response.StatusCode != http.StatusBadRequest || json.Unmarshal(answer, &refusal) != nil ||
		refusal.Code != "BAD_REQUEST" {
		return fmt.Errorf("%w: an experiment name of %d characters is answered with %d %.200s, and a database "+
			"that enforces the length of its columns refuses it with 400 BAD_REQUEST",
			errNotWhatItClaims, len(tooLongName), response.StatusCode, answer)
	}
	return nil
}

// plainHTTP asks the questions of verify. It is not http.DefaultClient,
// whose idle connections every test server closes when it stops, also the
// one a test running in parallel is about to use; and it keeps no
// connection open, so there is none to lose that way.
var plainHTTP = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

func statusWithoutCredentials(server Server) int {
	if server.HasAuth() {
		return http.StatusUnauthorized
	}
	return http.StatusOK
}

func get(ctx context.Context, address string, asAdmin bool) (int, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, nil, err
	}
	if asAdmin {
		request.SetBasicAuth(AdminUsername, AdminPassword)
	}
	response, err := plainHTTP.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	return response.StatusCode, body, err
}

// ProviderConfig is a provider block for the server, as its administrator
// where the server has users.
func (target Target) ProviderConfig() string {
	if !target.Server.HasAuth() {
		return ProviderBlock{TrackingURI: target.URL}.String()
	}
	return target.ProviderConfigAs(AdminUsername, AdminPassword)
}

// ProviderConfigAs is a provider block for the server as another user.
func (target Target) ProviderConfigAs(username, password string) string {
	return ProviderBlock{TrackingURI: target.URL, Username: username, Password: password}.String()
}

// ProviderBlock is a provider block of a test configuration. Attributes
// left empty are left out.
type ProviderBlock struct {
	TrackingURI string
	Username    string
	Password    string
	Token       string
	Workspace   string
}

// String renders the block as Terraform configuration.
func (b ProviderBlock) String() string {
	var block strings.Builder
	block.WriteString("provider \"mlflow\" {\n")
	for _, attribute := range []struct{ name, value string }{
		{"tracking_uri", b.TrackingURI},
		{"username", b.Username},
		{"password", b.Password},
		{"token", b.Token},
		{"workspace", b.Workspace},
	} {
		if attribute.value != "" {
			fmt.Fprintf(&block, "  %s = %q\n", attribute.name, attribute.value)
		}
	}
	block.WriteString("}\n")
	return block.String()
}

// Client returns a second client for the server, as its administrator. The
// tests use it to ask the server what it holds and to change things behind
// the provider's back.
func (target Target) Client(t *testing.T) *client.Client {
	t.Helper()
	cfg := client.Config{TrackingURI: target.URL, MaxRetries: client.DefaultMaxRetries, ProviderVersion: "acctest-check"}
	if target.Server.HasAuth() {
		cfg.Username, cfg.Password = AdminUsername, AdminPassword
	}
	second, err := client.New(cfg)
	if err != nil {
		t.Fatalf("second client for %q: %v", target.Server, err)
	}
	return second
}

// Recorded returns a target that reaches the same server through a proxy
// in the test process, and a function that returns the path of every
// request that went through so far, as it was sent. A test uses it to see
// what the provider sends, where the server would not tell: MLflow answers
// a path with a doubled slash like the path without it.
func (target Target) Recorded(t *testing.T) (Target, func() []string) {
	t.Helper()
	proxied, sent := target.Sent(t)
	return proxied, func() []string {
		requests := sent()
		paths := make([]string, len(requests))
		for i, request := range requests {
			paths[i] = request.Path
		}
		return paths
	}
}

// Request is one request that went through the proxy of Sent.
type Request struct {
	Method string
	// Path is the path as it was sent, with the prefix of the server.
	Path string
	// Body is what the request carried, as it was sent.
	Body string
	// Agent is the User-Agent of the request, in which the provider names
	// itself and its version: it tells which provider sent the request.
	Agent string
}

// Sent is Recorded with all of each request: the method, the path and the
// body. It shows what no answer of the server does: that a request was not
// sent at all, and what a request left out. The value of a secret travels
// in such a body and comes back in no answer.
func (target Target) Sent(t *testing.T) (Target, func() []Request) {
	t.Helper()
	var (
		mu       sync.Mutex
		requests []Request
	)
	proxied := target.proxied(t, nil, func(r *httputil.ProxyRequest) {
		var body []byte
		if r.Out.Body != nil {
			// Read here and put back, so that the server gets what the
			// provider sent. A body that cannot be read is sent on as far as
			// it came, and the server answers for it.
			body, _ = io.ReadAll(r.Out.Body)
			r.Out.Body = io.NopCloser(bytes.NewReader(body))
		}
		mu.Lock()
		requests = append(requests, Request{
			Method: r.In.Method, Path: r.In.URL.EscapedPath(), Body: string(body), Agent: r.In.UserAgent(),
		})
		mu.Unlock()
	})
	return proxied, func() []Request {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(requests)
	}
}

// AddressedAs returns a target that reaches the same server through a
// proxy in the test process which names the server by another host, as a
// reverse proxy or a Kubernetes service in front of MLflow does. The test
// servers publish their ports on 127.0.0.1, which MLflow always accepts, so
// this is how a test meets the server's check of the host name.
func (target Target) AddressedAs(t *testing.T, host string) Target {
	t.Helper()
	return target.proxied(t, nil, func(r *httputil.ProxyRequest) {
		r.Out.Host = host
	})
}

// StartedLater returns a target that reaches the same server through a
// proxy in the test process which answers every request with 502, as a
// proxy does whose server is not up, until the function it returns with
// the target is called. A test uses it for a server that the apply itself
// starts: one that is not there when the plan is made.
func (target Target) StartedLater(t *testing.T) (Target, func()) {
	t.Helper()
	var started atomic.Bool
	return target.proxied(t, started.Load, func(*httputil.ProxyRequest) {}), func() { started.Store(true) }
}

// proxied starts a proxy to the server for the life of the test. edit sees
// every request after it was pointed at the server and before it is sent.
// While up, when there is one, says no, nothing is sent to the server.
func (target Target) proxied(t *testing.T, up func() bool, edit func(r *httputil.ProxyRequest)) Target {
	t.Helper()
	upstream, err := url.Parse(target.URL)
	if err != nil {
		t.Fatalf("the address of the server %q: %v", target.Server, err)
	}
	prefix := upstream.Path
	// The proxy forwards the path as it came, so the prefix of the server
	// stays part of the address the test gives to the provider.
	upstream.Path = ""

	// A transport of its own: the shared one loses its idle connections
	// whenever a test server elsewhere in the process stops. It lets go of
	// an idle connection before MLflow does, as the client of the provider.
	transport := &http.Transport{IdleConnTimeout: time.Second}
	forward := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(upstream)
			edit(r)
		},
	}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if up != nil && !up() {
			http.Error(w, "<html><head><title>502 Bad Gateway</title></head></html>", http.StatusBadGateway)
			return
		}
		forward.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		proxy.Close()
		transport.CloseIdleConnections()
	})

	target.URL = proxy.URL + prefix
	return target
}

// ChecksPass is a state check for the check blocks of a configuration.
// Terraform reports a check block that fails as a warning and goes on, so a
// test step passes with it; this check fails the step. Each name given has
// to be a check block of the configuration, and every check block has to
// pass.
func ChecksPass(names ...string) statecheck.StateCheck {
	return checksPass{names: names}
}

type checksPass struct {
	names []string
}

func (c checksPass) CheckState(
	_ context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse,
) {
	resp.Error = checkResults(req.State, c.names)
}

func checkResults(state *tfjson.State, names []string) error {
	if state == nil {
		return errors.New("there is no state to read the results of the check blocks from")
	}
	results := map[string]tfjson.CheckStatus{}
	for _, result := range state.Checks {
		if result.Address.Kind != tfjson.CheckKindCheckBlock {
			continue
		}
		results[result.Address.Name] = result.Status
		if result.Status != tfjson.CheckStatusPass {
			return fmt.Errorf("the check block %q has the status %q, want %q",
				result.Address.Name, result.Status, tfjson.CheckStatusPass)
		}
	}
	for _, name := range names {
		if _, found := results[name]; !found {
			return fmt.Errorf("the state has no result for the check block %q; it has results for %v",
				name, slices.Sorted(maps.Keys(results)))
		}
	}
	return nil
}

// RandomName returns a name no other test and no earlier run uses, so
// that tests do not meet each other's objects on a shared server.
func RandomName(kind string) string {
	return fmt.Sprintf("tfacc-%s-%s", kind, testingacctest.RandStringFromCharSet(10, testingacctest.CharSetAlphaNum))
}

// ErrorPattern matches a sentence in the output of Terraform, which wraps
// long lines and draws a bar in front of each: any run of white space and
// bars stands for the spaces of the sentence.
func ErrorPattern(sentence string) *regexp.Regexp {
	words := strings.Fields(sentence)
	for i, word := range words {
		words[i] = regexp.QuoteMeta(word)
	}
	return regexp.MustCompile(strings.Join(words, `[\s│]+`))
}

// noStatement matches any text that does not hold "[S", the first two
// characters of "[SQL:", which is how the error of a database announces the
// statement that failed and its parameters.
const noStatement = `(?s:[^\[]|\[[^S])*`

// ErrorPatternWithoutSQL is ErrorPattern for an error that MLflow passes on
// from its database. The whole output of the step has to match: the
// sentence is in it, and the statement of the database is not. MLflow's
// message for a name that is taken ends with the statement and its
// parameters, and for a user those hold the password hash.
func ErrorPatternWithoutSQL(sentence string) *regexp.Regexp {
	return regexp.MustCompile(`^` + noStatement + ErrorPattern(sentence).String() + noStatement + `$`)
}

// noDatabase matches any text that holds none of "[S", "(s" and "(p". The
// first announces the statement of a database. The other two are how the
// error of a database starts where MLflow passes it on, with the driver and
// the class of the error in brackets: "(sqlite3.IntegrityError)", and
// "(psycopg2.errors.UniqueViolation)" or "(psycopg.errors.UniqueViolation)"
// for PostgreSQL. The words of the database about a name that is taken
// follow them, in front of the statement, so that a message that was cut
// before the statement still has them.
const noDatabase = `(?s:[^\[(]|\[[^S]|\([^sp])*`

// ErrorPatternWithoutDatabase is ErrorPattern for an error about a name
// that is taken, where the provider says in its own words who holds the
// name. The whole output of the step has to match: the sentence is in it,
// and nothing a database said is, neither its statement nor its words in
// front of the statement.
func ErrorPatternWithoutDatabase(sentence string) *regexp.Regexp {
	return regexp.MustCompile(`^` + noDatabase + ErrorPattern(sentence).String() + noDatabase + `$`)
}
