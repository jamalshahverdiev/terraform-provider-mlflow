package client

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

const (
	versionRoute    = "GET /version"
	serverInfoRoute = "GET /api/3.0/mlflow/server-info"
	userRoute       = "GET /api/2.0/mlflow/users/current"
)

const loginPage = `<!DOCTYPE html>
<html><head><title>Sign in to Example SSO</title></head><body><form action="/oauth2/start"></form></body></html>`

func TestServerDetection(t *testing.T) {
	t.Parallel()
	ok := func(body string) reply { return reply{status: http.StatusOK, body: body} }
	unauthenticated := reply{status: http.StatusUnauthorized, body: testdata(t, "unauthenticated.txt")}
	forbidden := reply{status: http.StatusForbidden, body: testdata(t, "forbidden.txt")}
	nonAdmin := ok(`{"is_basic_auth":true,"user":{"id":2,"is_admin":false,"username":"probe-user"}}`)
	newest := capability.Version{Major: 3, Minor: 18, Patch: 1}
	// In an expected text these stand for the address of the server of the
	// case, and for its host and port.
	const (
		itsAddress = "{address of the server}"
		itsHost    = "{host of the server}"
	)

	tests := []struct {
		name   string
		routes map[string]reply // laid over a plain server of the newest release
		edit   func(*Config)
		want   capability.ServerInfo
		// wantErr lists what the error must say; empty means success.
		wantErr []string
		// wantRequests is how many requests the server must have seen.
		wantRequests int
	}{
		{
			name:         "plain server",
			want:         capability.ServerInfo{Version: newest, StoreType: "SqlStore", GatewayEnabled: true},
			wantRequests: 3,
		},
		{
			name:   "auth app, administrator",
			routes: map[string]reply{userRoute: ok(testdata(t, "users-current.json"))},
			want: capability.ServerInfo{
				Version: newest, StoreType: "SqlStore", GatewayEnabled: true,
				AuthEnabled: true, CurrentUser: "admin", IsAdmin: true,
			},
			wantRequests: 3,
		},
		{
			name:   "auth app, not an administrator",
			routes: map[string]reply{userRoute: nonAdmin},
			want: capability.ServerInfo{
				Version: newest, StoreType: "SqlStore", GatewayEnabled: true,
				AuthEnabled: true, CurrentUser: "probe-user",
			},
			wantRequests: 3,
		},
		{
			name: "auth app with workspaces",
			routes: map[string]reply{
				serverInfoRoute: ok(strings.Replace(testdata(t, "server-info-3.18.1.json"),
					`"workspaces_enabled":false`, `"workspaces_enabled":true`, 1)),
				userRoute: ok(testdata(t, "users-current.json")),
			},
			want: capability.ServerInfo{
				Version: newest, StoreType: "SqlStore", GatewayEnabled: true, WorkspacesEnabled: true,
				AuthEnabled: true, CurrentUser: "admin", IsAdmin: true,
			},
			wantRequests: 3,
		},
		{
			name: "oldest release: no gateway switch, a database means a gateway",
			routes: map[string]reply{
				versionRoute:    ok("3.14.0"),
				serverInfoRoute: ok(testdata(t, "server-info-3.14.0.json")),
			},
			want: capability.ServerInfo{
				Version: capability.Version{Major: 3, Minor: 14}, StoreType: "SqlStore", GatewayEnabled: true,
			},
			wantRequests: 3,
		},
		{
			name: "middle release",
			routes: map[string]reply{
				versionRoute:    ok("3.15.2"),
				serverInfoRoute: ok(testdata(t, "server-info-3.15.2.json")),
			},
			want: capability.ServerInfo{
				Version: capability.Version{Major: 3, Minor: 15, Patch: 2}, StoreType: "SqlStore", GatewayEnabled: true,
			},
			wantRequests: 3,
		},
		{
			name:         "file store without a gateway switch: no gateway",
			routes:       map[string]reply{serverInfoRoute: ok(`{"store_type":"FileStore","workspaces_enabled":false}`)},
			want:         capability.ServerInfo{Version: newest, StoreType: "FileStore"},
			wantRequests: 3,
		},
		{
			name: "gateway switched off on a database",
			routes: map[string]reply{serverInfoRoute: ok(
				`{"store_type":"SqlStore","workspaces_enabled":false,"features_enabled":{"gateway":false}}`)},
			want:         capability.ServerInfo{Version: newest, StoreType: "SqlStore"},
			wantRequests: 3,
		},
		{
			name:         "a store that is neither",
			routes:       map[string]reply{serverInfoRoute: ok(`{"store_type":null,"workspaces_enabled":false}`)},
			want:         capability.ServerInfo{Version: newest},
			wantRequests: 3,
		},
		{
			name:         "a development build",
			routes:       map[string]reply{versionRoute: ok("3.19.0.dev0\n")},
			want:         capability.ServerInfo{Version: capability.Version{Major: 3, Minor: 19}, StoreType: "SqlStore", GatewayEnabled: true},
			wantRequests: 3,
		},
		{
			name:   "older than the oldest supported release",
			routes: map[string]reply{versionRoute: ok("3.12.0")},
			wantErr: []string{
				"runs MLflow 3.12.0, which is older than 3.14.0, the oldest release this provider is tested against",
			},
			wantRequests: 1,
		},
		{
			name:         "one patch below the oldest supported release",
			routes:       map[string]reply{versionRoute: ok("3.13.9")},
			wantErr:      []string{"runs MLflow 3.13.9, which is older than 3.14.0"},
			wantRequests: 1,
		},
		{
			// Zero in every part is also what "not known" looks like inside
			// the provider; a server that says so must not pass for that.
			name:         "a server that reports 0.0.0",
			routes:       map[string]reply{versionRoute: ok("0.0.0")},
			wantErr:      []string{"runs MLflow 0.0.0, which is older than 3.14.0"},
			wantRequests: 1,
		},
		{
			name:   "wrong password",
			routes: map[string]reply{versionRoute: unauthenticated},
			edit:   func(c *Config) { c.Username, c.Password = "ada", "wrong-password-0000" },
			wantErr: []string{
				"authentication failed", `rejected the password of user "ada"`, "GET /version: HTTP 401",
				"You are not authenticated.",
			},
			wantRequests: 1,
		},
		{
			name:         "no credentials where the server wants them",
			routes:       map[string]reply{versionRoute: unauthenticated},
			wantErr:      []string{"authentication failed", "asks for credentials and the provider has none"},
			wantRequests: 1,
		},
		{
			name:         "a token the server does not accept",
			routes:       map[string]reply{versionRoute: unauthenticated},
			edit:         func(c *Config) { c.Token = "tok-123" },
			wantErr:      []string{"authentication failed", "rejected the token"},
			wantRequests: 1,
		},
		{
			name:   "the version is denied to this user: go on without it",
			routes: map[string]reply{versionRoute: forbidden, userRoute: nonAdmin},
			want: capability.ServerInfo{
				StoreType: "SqlStore", GatewayEnabled: true, AuthEnabled: true, CurrentUser: "probe-user",
			},
			wantRequests: 3,
		},
		{
			name:         "the version is not a version: go on without it",
			routes:       map[string]reply{versionRoute: ok("unknown")},
			want:         capability.ServerInfo{StoreType: "SqlStore", GatewayEnabled: true},
			wantRequests: 3,
		},
		{
			name:         "the version is empty: go on without it",
			routes:       map[string]reply{versionRoute: ok("")},
			want:         capability.ServerInfo{StoreType: "SqlStore", GatewayEnabled: true},
			wantRequests: 3,
		},
		{
			name:         "the version route is missing: go on without it",
			routes:       map[string]reply{versionRoute: {status: 404, body: testdata(t, "missing-route.html")}},
			want:         capability.ServerInfo{StoreType: "SqlStore", GatewayEnabled: true},
			wantRequests: 3,
		},
		{
			name:   "a login page instead of the version",
			routes: map[string]reply{versionRoute: ok(loginPage)},
			wantErr: []string{
				"GET /version at " + itsAddress, `an HTML page titled "Sign in to Example SSO"`,
				"authenticating proxy",
			},
			wantRequests: 1,
		},
		{
			name: "a redirect to a login on another host",
			routes: map[string]reply{versionRoute: {
				status: 302, header: map[string]string{"Location": "https://sso.example/login?next=version"},
			}},
			wantErr: []string{
				"redirects to another address", "authenticating proxy",
				"HTTP 302, a redirect to https://sso.example/login?next=version that was not followed",
			},
			wantRequests: 1,
		},
		{
			// The version route is exempt from the host check, so the
			// second request is the first to be refused. Not "permission
			// denied" and not "not MLflow": the user has to hear what the
			// server wants changed.
			name:   "a host name the server does not accept",
			routes: map[string]reply{serverInfoRoute: {status: 403, body: testdata(t, "host-refused.txt")}},
			wantErr: []string{
				"refuses requests addressed to the host \"" + itsHost + "\"",
				"--allowed-hosts or the MLFLOW_SERVER_ALLOWED_HOSTS environment variable",
				"GET /api/3.0/mlflow/server-info: HTTP 403",
				"Invalid Host header",
			},
			wantRequests: 2,
		},
		{
			// Not "go on without it": that would let a busy moment switch
			// the check of the release off for the rest of the run.
			name:         "the version is rate-limited through every retry",
			routes:       map[string]reply{versionRoute: {status: 429, body: "slow down"}},
			wantErr:      []string{"GET /version: HTTP 429", "(after 5 attempts)"},
			wantRequests: 5,
		},
		{
			name:         "the server fails on the version",
			routes:       map[string]reply{versionRoute: {status: 500, body: "boom"}},
			edit:         func(c *Config) { c.MaxRetries = 0 },
			wantErr:      []string{"GET /version: HTTP 500"},
			wantRequests: 1,
		},
		{
			name: "not an MLflow server: nothing answers at server-info",
			routes: map[string]reply{
				versionRoute:    {status: 404, body: testdata(t, "missing-route.html")},
				serverInfoRoute: {status: 404, body: testdata(t, "missing-route.html")},
			},
			wantErr: []string{
				"does not answer like an MLflow server of release 3.14.0 or newer", "static prefix",
				"GET /api/3.0/mlflow/server-info: HTTP 404",
			},
			wantRequests: 2,
		},
		{
			// The oldest releases guard server-info with the login.
			name:         "server-info wants credentials",
			routes:       map[string]reply{versionRoute: forbidden, serverInfoRoute: unauthenticated},
			wantErr:      []string{"authentication failed", "GET /api/3.0/mlflow/server-info: HTTP 401"},
			wantRequests: 2,
		},
		{
			// What the newest release answers to a user who is not an
			// administrator when the tracking URI has a wrong path prefix:
			// the auth app guards a route it does not know. Every user may
			// read the real server-info, so this is the wrong address.
			name:   "server-info is denied: a wrong prefix, seen by a user who is not an administrator",
			routes: map[string]reply{versionRoute: forbidden, serverInfoRoute: forbidden},
			wantErr: []string{
				"does not answer like an MLflow server of release 3.14.0 or newer", "static prefix",
				"GET /api/3.0/mlflow/server-info: HTTP 403", "Permission denied",
			},
			wantRequests: 2,
		},
		{
			name:         "a login page instead of server-info",
			routes:       map[string]reply{serverInfoRoute: ok(loginPage)},
			wantErr:      []string{"GET /api/3.0/mlflow/server-info at " + itsAddress, "authenticating proxy"},
			wantRequests: 2,
		},
		{
			name:   "server-info is not JSON",
			routes: map[string]reply{serverInfoRoute: ok(`{"store_type": `)},
			wantErr: []string{
				"GET /api/3.0/mlflow/server-info at " + itsAddress, "the answer is not the JSON MLflow sends",
			},
			wantRequests: 2,
		},
		{
			name:   "the auth app will not say who the user is",
			routes: map[string]reply{userRoute: forbidden},
			want: capability.ServerInfo{
				Version: newest, StoreType: "SqlStore", GatewayEnabled: true, AuthEnabled: true,
			},
			wantRequests: 3,
		},
		{
			name:         "users/current wants credentials",
			routes:       map[string]reply{userRoute: unauthenticated},
			wantErr:      []string{"authentication failed", "GET /api/2.0/mlflow/users/current: HTTP 401"},
			wantRequests: 3,
		},
		{
			name:         "users/current fails",
			routes:       map[string]reply{userRoute: {status: 500, body: `{"error_code":"INTERNAL_ERROR","message":"db"}`}},
			wantErr:      []string{"GET /api/2.0/mlflow/users/current: HTTP 500 INTERNAL_ERROR: db"},
			wantRequests: 3,
		},
		// An answer to users/current that is neither MLflow's nor the 404
		// page must not be read as "no auth app": the provider would report
		// auth_enabled = false and stop asking for an administrator.
		{
			name:         "users/current answered by a proxy that cannot reach the server",
			routes:       map[string]reply{userRoute: {status: 502, body: "<html><body>Bad Gateway</body></html>"}},
			wantErr:      []string{"GET /api/2.0/mlflow/users/current: HTTP 502", "(after 5 attempts)"},
			wantRequests: 7,
		},
		{
			name:         "users/current fails in plain text",
			routes:       map[string]reply{userRoute: {status: 500, body: "Internal Server Error"}},
			wantErr:      []string{"GET /api/2.0/mlflow/users/current: HTTP 500, and the body is not an MLflow error"},
			wantRequests: 3,
		},
		{
			name:         "users/current does not take a GET",
			routes:       map[string]reply{userRoute: {status: 405, body: testdata(t, "method-not-allowed.html")}},
			wantErr:      []string{"GET /api/2.0/mlflow/users/current: HTTP 405", "405 Method Not Allowed"},
			wantRequests: 3,
		},
		{
			name:         "users/current without a user",
			routes:       map[string]reply{userRoute: ok(`{"is_basic_auth":true}`)},
			wantErr:      []string{"GET /api/2.0/mlflow/users/current at " + itsAddress, `the answer has no "user"`},
			wantRequests: 3,
		},
		{
			name:         "a login page instead of users/current",
			routes:       map[string]reply{userRoute: ok(loginPage)},
			wantErr:      []string{"GET /api/2.0/mlflow/users/current at " + itsAddress, "authenticating proxy"},
			wantRequests: 3,
		},
		{
			name: "an object that does not exist is not a missing route",
			routes: map[string]reply{userRoute: {
				status: 404, body: `{"error_code":"RESOURCE_DOES_NOT_EXIST","message":"User not found"}`,
			}},
			wantErr:      []string{"GET /api/2.0/mlflow/users/current: HTTP 404 RESOURCE_DOES_NOT_EXIST"},
			wantRequests: 3,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			maps.Copy(routes, tc.routes)
			server := newFake(t, routes)
			var edits []func(*Config)
			if tc.edit != nil {
				edits = append(edits, tc.edit)
			}
			c, _ := newTestClient(t, server.URL, edits...)

			got, err := c.Server(t.Context())
			if requests := len(server.seenRequests()); requests != tc.wantRequests {
				t.Errorf("the server saw %d requests, want %d", requests, tc.wantRequests)
			}
			if len(tc.wantErr) == 0 {
				if err != nil {
					t.Fatalf("Server() = %v", err)
				}
				if got != tc.want {
					t.Errorf("Server() =\n  %+v\nwant\n  %+v", got, tc.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("Server() = %+v, want an error with %q", got, tc.wantErr)
			}
			// Where the server of a case listens is known only now. It is the
			// IPv4 loopback as a rule, and the IPv6 one on a machine that has
			// no port left on the first.
			address := strings.NewReplacer(itsAddress, server.URL, itsHost, strings.TrimPrefix(server.URL, "http://"))
			for _, want := range tc.wantErr {
				if want = address.Replace(want); !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q\nwant it to contain %q", err, want)
				}
			}
		})
	}
}

func TestServerIsAskedOnce(t *testing.T) {
	t.Parallel()
	server := newFake(t, authServer(t))
	c, _ := newTestClient(t, server.URL)

	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			if _, err := c.Server(t.Context()); err != nil {
				t.Errorf("Server() = %v", err)
			}
			if _, err := c.InWorkspace("team-a").Server(t.Context()); err != nil {
				t.Errorf("Server() of a workspace copy = %v", err)
			}
		})
	}
	group.Wait()
	for _, route := range []string{"/version", "/api/3.0/mlflow/server-info", "/api/2.0/mlflow/users/current"} {
		if got := server.count("GET", route); got != 1 {
			t.Errorf("GET %s arrived %d times, want once", route, got)
		}
	}
}

// TestARefusalIsKept: what the server said about itself does not change
// during a run, so it is asked once, also when the answer is a refusal.
func TestARefusalIsKept(t *testing.T) {
	t.Parallel()
	missing := reply{status: 404, body: testdata(t, "missing-route.html")}
	tests := []struct {
		name         string
		routes       map[string]reply
		wantErr      string
		wantRequests int
	}{
		{
			name:    "a release that is too old",
			routes:  map[string]reply{versionRoute: {status: 200, body: "3.9.0"}},
			wantErr: "older than 3.14.0", wantRequests: 1,
		},
		{
			name:    "rejected credentials",
			routes:  map[string]reply{versionRoute: {status: 401, body: testdata(t, "unauthenticated.txt")}},
			wantErr: "authentication failed", wantRequests: 1,
		},
		{
			name: "a redirect to a login",
			routes: map[string]reply{versionRoute: {
				status: 302, header: map[string]string{"Location": "https://sso.example/login"},
			}},
			wantErr: "redirects to another address", wantRequests: 1,
		},
		{
			name:    "a login page",
			routes:  map[string]reply{versionRoute: {status: 200, body: loginPage}},
			wantErr: "authenticating proxy", wantRequests: 1,
		},
		{
			name:    "an address that is not MLflow's",
			routes:  map[string]reply{versionRoute: missing, serverInfoRoute: missing},
			wantErr: "does not answer like an MLflow server", wantRequests: 2,
		},
		{
			name:    "a host name the server does not accept",
			routes:  map[string]reply{serverInfoRoute: {status: 403, body: testdata(t, "host-refused.txt")}},
			wantErr: "refuses requests addressed to the host", wantRequests: 2,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			maps.Copy(routes, tc.routes)
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)
			_, first := c.Server(t.Context())
			_, second := c.InWorkspace("team-a").Server(t.Context())
			if first == nil || !strings.Contains(first.Error(), tc.wantErr) {
				t.Fatalf("Server() = %v, want an error with %q", first, tc.wantErr)
			}
			if second == nil || first.Error() != second.Error() {
				t.Fatalf("Server() = %v, then %v; want the same refusal twice", first, second)
			}
			if got := len(server.seenRequests()); got != tc.wantRequests {
				t.Errorf("the server saw %d requests, want %d: the refusal was asked for again", got, tc.wantRequests)
			}
		})
	}
}

// TestAPassingFailureIsNotKept: a failure that says nothing about the
// server must not decide the rest of the run. Each stand-in fails while
// "down" is set and is a plain server afterwards.
func TestAPassingFailureIsNotKept(t *testing.T) {
	t.Parallel()
	const afterRetries = 1 + DefaultMaxRetries
	tests := []struct {
		name string
		// failing is the answer of the one route that fails while down.
		route   string
		failing reply
		wantErr string
		// wantRequests is what the failed round costs.
		wantRequests int
	}{
		{
			name: "the proxy cannot reach the server", route: versionRoute,
			failing: reply{status: 502, body: "<html><body>Bad Gateway</body></html>"},
			wantErr: "GET /version: HTTP 502", wantRequests: afterRetries,
		},
		{
			name: "the server is unavailable", route: versionRoute,
			failing: reply{status: 503, body: testdata(t, "temporarily-unavailable.json")},
			wantErr: "GET /version: HTTP 503 TEMPORARILY_UNAVAILABLE", wantRequests: afterRetries,
		},
		{
			name: "the proxy gave up waiting", route: serverInfoRoute,
			failing: reply{status: 504, body: "Gateway Timeout"},
			wantErr: "GET /api/3.0/mlflow/server-info: HTTP 504", wantRequests: 1 + afterRetries,
		},
		{
			name: "the rate is limited", route: versionRoute,
			failing: reply{status: 429, body: "slow down"},
			wantErr: "GET /version: HTTP 429", wantRequests: afterRetries,
		},
		{
			name: "the server fails inside", route: userRoute,
			failing: reply{status: 500, body: `{"error_code":"INTERNAL_ERROR","message":"db"}`},
			wantErr: "GET /api/2.0/mlflow/users/current: HTTP 500 INTERNAL_ERROR", wantRequests: 3,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			var down atomic.Bool
			down.Store(true)
			method, path, _ := strings.Cut(tc.route, " ")
			server := newFakeFunc(t, func(r *http.Request) reply {
				if down.Load() && r.Method == method && r.URL.Path == path {
					return tc.failing
				}
				if answer, ok := routes[r.Method+" "+r.URL.Path]; ok {
					return answer
				}
				return reply{status: http.StatusNotFound, body: testdata(t, "missing-route.html")}
			})
			c, _ := newTestClient(t, server.URL)

			if _, err := c.Server(t.Context()); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Server() while the server is down = %v, want an error with %q", err, tc.wantErr)
			}
			if got := len(server.seenRequests()); got != tc.wantRequests {
				t.Fatalf("the failed round took %d requests, want %d", got, tc.wantRequests)
			}
			down.Store(false)
			info, err := c.Server(t.Context())
			if err != nil {
				t.Fatalf("Server() after the server came back = %v; the failure was kept as the answer", err)
			}
			if info.Version.String() != "3.18.1" || info.StoreType != "SqlStore" {
				t.Errorf("Server() = %+v", info)
			}
			if got := len(server.seenRequests()); got != tc.wantRequests+3 {
				t.Errorf("the server saw %d requests, want %d: three more to identify it", got, tc.wantRequests+3)
			}
			// And now that it is known, it is not asked again.
			if _, err := c.Server(t.Context()); err != nil || len(server.seenRequests()) != tc.wantRequests+3 {
				t.Errorf("a third call: err = %v, requests = %d", err, len(server.seenRequests()))
			}
		})
	}

	t.Run("no answer in time", func(t *testing.T) {
		t.Parallel()
		routes := plainServer(t)
		hang := make(chan struct{})
		var down atomic.Bool
		down.Store(true)
		server := newFakeFunc(t, func(r *http.Request) reply {
			if down.Load() {
				<-hang
			}
			if answer, ok := routes[r.Method+" "+r.URL.Path]; ok {
				return answer
			}
			return reply{status: http.StatusNotFound, body: testdata(t, "missing-route.html")}
		})
		t.Cleanup(func() { close(hang) })
		c, _ := newTestClient(t, server.URL, func(c *Config) { c.RequestTimeout, c.MaxRetries = 50*time.Millisecond, 0 })

		_, err := c.Server(t.Context())
		if _, ok := errors.AsType[*RequestError](err); !ok || !strings.Contains(err.Error(), "Client.Timeout") {
			t.Fatalf("Server() = %v, want a RequestError for the timeout", err)
		}
		down.Store(false)
		// The short timeout was for the server that hangs; a busy machine
		// may need longer than that for one that answers.
		c.http.Timeout = DefaultRequestTimeout
		if _, err := c.Server(t.Context()); err != nil {
			t.Fatalf("Server() after the server came back = %v; the timeout was kept as the answer", err)
		}
	})

	t.Run("nothing listens", func(t *testing.T) {
		t.Parallel()
		c, _ := newTestClient(t, nothingListens, func(c *Config) { c.MaxRetries = 0 })
		if _, err := c.Server(t.Context()); err == nil {
			t.Fatal("Server() = nil")
		}
		if c.detection.kept != nil {
			t.Errorf("the client kept %v as what the server is", c.detection.kept.err)
		}
	})
}

// IsPassing is what lets a plan go on without a server that an apply may
// yet start: only a failure that says nothing about the server is one.
func TestIsPassing(t *testing.T) {
	t.Parallel()
	down := &RequestError{Method: http.MethodGet, Path: "/version", Err: errors.New("connection refused")}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "no answer", err: down, want: true},
		{name: "no answer, after the retries", err: fmt.Errorf("%w (after 5 attempts)", down), want: true},
		{name: "the rate is limited", err: &APIError{Status: http.StatusTooManyRequests}, want: true},
		{name: "a proxy without its server", err: &APIError{Status: http.StatusBadGateway}, want: true},
		{name: "a busy server", err: &APIError{Status: http.StatusServiceUnavailable}, want: true},
		{name: "an error of the server", err: &APIError{Status: http.StatusInternalServerError}, want: true},
		{name: "credentials that are refused", err: &APIError{Status: http.StatusUnauthorized}},
		{name: "an address that is not MLflow's", err: &APIError{Status: http.StatusNotFound}},
		{name: "a redirect", err: &APIError{Status: http.StatusFound}},
		{name: "a release that is too old", err: errors.New("the server runs MLflow 3.13.0")},
		{name: "no error"},
	}
	for _, tc := range tests {
		if got := IsPassing(tc.err); got != tc.want {
			t.Errorf("%s: IsPassing(%v) = %t, want %t", tc.name, tc.err, got, tc.want)
		}
	}
}

func TestACancelledDetectionIsNotKept(t *testing.T) {
	t.Parallel()
	server := newFake(t, plainServer(t))
	c, _ := newTestClient(t, server.URL)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Server(cancelled); err == nil {
		t.Fatal("Server() on a cancelled context = nil")
	}
	info, err := c.Server(t.Context())
	if err != nil {
		t.Fatalf("Server() after a cancelled call = %v; the cancellation was kept as the answer", err)
	}
	if info.Version.String() != "3.18.1" {
		t.Errorf("Server() = %+v", info)
	}
}

// slowServer is a plain server whose first request waits until release is
// closed, and tells through arrived that it has come in.
func slowServer(t *testing.T) (server *fake, arrived, release chan struct{}) {
	t.Helper()
	routes := plainServer(t)
	arrived, release = make(chan struct{}), make(chan struct{})
	var first sync.Once
	server = newFakeFunc(t, func(r *http.Request) reply {
		first.Do(func() {
			close(arrived)
			<-release
		})
		if answer, ok := routes[r.Method+" "+r.URL.Path]; ok {
			return answer
		}
		return reply{status: http.StatusNotFound, body: testdata(t, "missing-route.html")}
	})
	return server, arrived, release
}

// TestAWaitingCallLeavesWhenItsContextEnds: the calls that wait for the
// first one's answer are not tied to its network I/O.
func TestAWaitingCallLeavesWhenItsContextEnds(t *testing.T) {
	t.Parallel()
	server, arrived, release := slowServer(t)
	c, _ := newTestClient(t, server.URL)

	asked := make(chan error, 1)
	go func() {
		_, err := c.Server(t.Context())
		asked <- err
	}()
	<-arrived

	impatient, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	waited := make(chan error, 1)
	go func() {
		_, err := c.Server(impatient)
		waited <- err
	}()
	select {
	case err := <-waited:
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "waiting to hear what the MLflow server") {
			t.Errorf("the waiting call = %v, want its own deadline", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the waiting call was still held ten seconds after its context ended")
	}

	close(release)
	if err := <-asked; err != nil {
		t.Fatalf("the first call = %v", err)
	}
	// The call that left changed nothing: the answer of the first is kept.
	if _, err := c.Server(t.Context()); err != nil || len(server.seenRequests()) != 3 {
		t.Errorf("a later call: err = %v, requests = %d; want the kept answer and 3", err, len(server.seenRequests()))
	}
}

// TestAWaitingCallOutlivesTheOneThatAsked: when the call that asks is
// cancelled, the ones that waited for it ask themselves.
func TestAWaitingCallOutlivesTheOneThatAsked(t *testing.T) {
	t.Parallel()
	server, arrived, release := slowServer(t)
	c, _ := newTestClient(t, server.URL)

	leaving, cancel := context.WithCancel(t.Context())
	asked := make(chan error, 1)
	go func() {
		_, err := c.Server(leaving)
		asked <- err
	}()
	<-arrived
	waited := make(chan error, 1)
	go func() {
		_, err := c.Server(t.Context())
		waited <- err
	}()

	cancel()
	if err := <-asked; !errors.Is(err, context.Canceled) {
		t.Fatalf("the cancelled call = %v, want context.Canceled", err)
	}
	close(release)
	if err := <-waited; err != nil {
		t.Fatalf("the call that waited = %v; it was failed by a cancellation that was not its own", err)
	}
}

// TestDetectionRequests checks what the three questions carry: the
// credentials and the extra headers, and never a workspace.
func TestDetectionRequests(t *testing.T) {
	t.Parallel()
	server := newFake(t, authServer(t))
	c, _ := newTestClient(t, server.URL+"/", func(c *Config) {
		c.Username, c.Password = "admin", "admin-password-1234"
		c.Workspace = "team-a"
		c.Headers = map[string]string{"X-Proxy-Key": "k1"}
	})
	if _, err := c.Server(t.Context()); err != nil {
		t.Fatalf("Server() = %v", err)
	}
	requests := server.seenRequests()
	wantPaths := []string{"/version", "/api/3.0/mlflow/server-info", "/api/2.0/mlflow/users/current"}
	if len(requests) != len(wantPaths) {
		t.Fatalf("the server saw %d requests, want %d", len(requests), len(wantPaths))
	}
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("admin:admin-password-1234"))
	for i, sent := range requests {
		if sent.method != "GET" || sent.path != wantPaths[i] {
			t.Errorf("request %d = %s %s, want GET %s", i+1, sent.method, sent.path, wantPaths[i])
		}
		if got := sent.header.Get("Authorization"); got != basic {
			t.Errorf("%s: Authorization = %q", sent.path, got)
		}
		if got := sent.header.Get("X-Proxy-Key"); got != "k1" {
			t.Errorf("%s: X-Proxy-Key = %q", sent.path, got)
		}
		if got := sent.header.Values(workspaceHeader); len(got) != 0 {
			t.Errorf("%s carried the workspace header %q; a server without workspaces fails such a request", sent.path, got)
		}
	}
}

func TestWorkspace(t *testing.T) {
	t.Parallel()
	withWorkspaces := func(t *testing.T) map[string]reply {
		routes := authServer(t)
		routes[serverInfoRoute] = reply{status: 200, body: `{"store_type":"SqlStore","workspaces_enabled":true}`}
		return routes
	}
	created := reply{status: 200, body: `{"user":{"id":"3","is_admin":false,"username":"bob"}}`}

	t.Run("set on a server without workspaces: an error before any call", func(t *testing.T) {
		t.Parallel()
		routes := authServer(t)
		routes["POST /api/2.0/mlflow/users/create"] = created
		server := newFake(t, routes)
		c, _ := newTestClient(t, server.URL, func(c *Config) { c.Workspace = "team-a" })

		_, err := c.CreateUser(t.Context(), "bob", "a-long-password-1")
		want := `the workspace "team-a" is set, but the MLflow server at ` + server.URL + ` runs without workspaces`
		if err == nil || err.Error() != want {
			t.Fatalf("CreateUser() = %v, want %q", err, want)
		}
		if got := server.count("POST", "/api/2.0/mlflow/users/create"); got != 0 {
			t.Errorf("the call was sent %d times", got)
		}
	})

	t.Run("sent with API calls where the server has workspaces", func(t *testing.T) {
		t.Parallel()
		routes := withWorkspaces(t)
		routes["POST /api/2.0/mlflow/experiments/create"] = reply{status: 200, body: testdata(t, "experiment-create.json")}
		routes["POST /api/2.0/mlflow/users/create"] = created
		server := newFake(t, routes)
		c, _ := newTestClient(t, server.URL)

		for _, tc := range []struct {
			client *Client
			want   string
		}{
			{client: c, want: ""},
			{client: c.InWorkspace("team-a"), want: "team-a"},
			{client: c.InWorkspace("team-a").InWorkspace("team-b"), want: "team-b"},
			{client: c.InWorkspace("team-a").InWorkspace(""), want: ""},
		} {
			if _, err := tc.client.CreateExperiment(t.Context(), "probe-experiment", "", nil); err != nil {
				t.Fatalf("CreateExperiment() = %v", err)
			}
			requests := server.seenRequests()
			last := requests[len(requests)-1]
			if got := strings.Join(last.header.Values(workspaceHeader), "|"); got != tc.want {
				t.Errorf("workspace header = %q, want %q", got, tc.want)
			}
			// A user is in no workspace, and neither is a call about one.
			if _, err := tc.client.CreateUser(t.Context(), "bob", "a-long-password-1"); err != nil {
				t.Fatalf("CreateUser() = %v", err)
			}
			requests = server.seenRequests()
			if got := requests[len(requests)-1].header.Values(workspaceHeader); len(got) != 0 {
				t.Errorf("the create of a user carried the workspace header %q", got)
			}
		}
		if c.workspace != "" {
			t.Errorf("InWorkspace changed the client it was called on: %q", c.workspace)
		}
	})
}

func TestAPICallsStopAtAServerThatIsTooOld(t *testing.T) {
	t.Parallel()
	server := newFake(t, map[string]reply{
		versionRoute:                        {status: 200, body: "3.13.0"},
		"POST /api/2.0/mlflow/users/create": {status: 200, body: `{"user":{"id":3,"username":"bob"}}`},
	})
	c, _ := newTestClient(t, server.URL)
	_, err := c.CreateUser(t.Context(), "bob", "a-long-password-1")
	if err == nil || !strings.Contains(err.Error(), "older than 3.14.0") {
		t.Fatalf("CreateUser() = %v, want the refusal of the old server", err)
	}
	if got := server.count("POST", "/api/2.0/mlflow/users/create"); got != 0 {
		t.Errorf("the write was sent %d times to a server the provider refuses", got)
	}
}
