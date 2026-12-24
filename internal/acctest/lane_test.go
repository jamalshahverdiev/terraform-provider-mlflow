package acctest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

// inEnvironment is an environment that holds the given variables.
func inEnvironment(values map[string]string) environment {
	return func(name string) string { return values[name] }
}

func TestReadLane(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		version     string
		servers     string
		wantVersion string
		wantServers []Server
		wantErr     string
	}{
		{
			name: "all four", version: "3.18.1", servers: "plain,auth,authws,authws-pg",
			wantVersion: "3.18.1", wantServers: []Server{Plain, Auth, AuthWS, AuthWSPG},
		},
		{name: "one", version: "3.14.0", servers: "auth", wantVersion: "3.14.0", wantServers: []Server{Auth}},
		{
			name: "spaces around the names", version: "3.15.2", servers: " plain , authws ",
			wantVersion: "3.15.2", wantServers: []Server{Plain, AuthWS},
		},
		{name: "no version", servers: "plain", wantErr: "MLFLOW_VERSION must be the MLflow release of the test servers"},
		{name: "a version that is none", version: "latest", servers: "plain", wantErr: `"latest" is not an MLflow version`},
		{name: "no servers", version: "3.18.1", wantErr: "MLFLOW_ACC_SERVERS must list the test servers"},
		{name: "only spaces", version: "3.18.1", servers: "  ", wantErr: "MLFLOW_ACC_SERVERS must list the test servers"},
		{name: "an unknown server", version: "3.18.1", servers: "plain,authws-mysql", wantErr: `names "authws-mysql", which is not one of`},
		{name: "an empty name", version: "3.18.1", servers: "plain,,auth", wantErr: `names "", which is not one of`},
		{name: "a server twice", version: "3.18.1", servers: "plain,auth,plain", wantErr: `names "plain" twice`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lane, err := readLane(inEnvironment(map[string]string{envVersion: tc.version, envServers: tc.servers}))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("readLane() error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("readLane() = %v", err)
			}
			if lane.Version.String() != tc.wantVersion || fmt.Sprint(lane.Servers) != fmt.Sprint(tc.wantServers) {
				t.Errorf("readLane() = %s %v, want %s %v", lane.Version, lane.Servers, tc.wantVersion, tc.wantServers)
			}
		})
	}
}

func TestUseServer(t *testing.T) {
	t.Parallel()
	all := Lane{Version: capability.Newest(), Servers: []Server{Plain, Auth, AuthWS}}
	plainOnly := Lane{Version: capability.Newest(), Servers: []Server{Plain}}
	undeclared := errors.New("MLFLOW_ACC_SERVERS must list the test servers")
	tests := []struct {
		name       string
		enabled    bool
		lane       Lane
		laneErr    error
		server     Server
		want       verdict
		wantReason string
	}{
		{name: "not an acceptance run", lane: all, server: Auth, want: skip, wantReason: "TF_ACC=1"},
		{
			name: "not an acceptance run, and nothing declared either", laneErr: undeclared, server: Auth,
			want: skip, wantReason: "TF_ACC=1",
		},
		{name: "declared", enabled: true, lane: all, server: AuthWS, want: run},
		{
			name: "the lane has other servers", enabled: true, lane: plainOnly, server: Auth,
			want: skip, wantReason: `this lane does not have the server "auth"`,
		},
		{
			// The case the rule exists for: an acceptance run that declares
			// nothing must not turn every test into a skip.
			name: "an acceptance run that declares nothing", enabled: true, laneErr: undeclared, server: Plain,
			want: fail, wantReason: "MLFLOW_ACC_SERVERS must list the test servers",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, reason := useServer(tc.enabled, tc.lane, tc.laneErr, tc.server)
			if got != tc.want || !strings.Contains(reason, tc.wantReason) {
				t.Errorf("useServer() = %d, %q; want %d and a reason with %q", got, reason, tc.want, tc.wantReason)
			}
			if got != run && reason == "" {
				t.Error("a test that does not run must say why")
			}
		})
	}
}

func TestUseFeature(t *testing.T) {
	t.Parallel()
	at := func(version string) Lane {
		parsed, err := capability.ParseVersion(version)
		if err != nil {
			t.Fatal(err)
		}
		return Lane{Version: parsed, Servers: []Server{Plain, Auth, AuthWS}}
	}
	tests := []struct {
		name       string
		lane       Lane
		server     Server
		feature    capability.Feature
		want       verdict
		wantReason string
	}{
		{name: "tracking everywhere", lane: at("3.14.0"), server: Plain, feature: capability.Tracking, want: run},
		{name: "webhooks without the auth app", lane: at("3.14.0"), server: Plain, feature: capability.Webhooks, want: run},
		{name: "webhooks as the administrator", lane: at("3.14.0"), server: Auth, feature: capability.Webhooks, want: run},
		{name: "access management on auth", lane: at("3.18.1"), server: Auth, feature: capability.Auth, want: run},
		{name: "workspaces on authws", lane: at("3.18.1"), server: AuthWS, feature: capability.Workspaces, want: run},
		{name: "gateway on every server", lane: at("3.15.2"), server: Plain, feature: capability.Gateway, want: run},
		{
			name: "a release older than the feature skips", lane: at("3.11.0"), server: Auth,
			feature: capability.GatewayBudgets, want: skip,
			wantReason: "AI Gateway budget policies: in MLflow since 3.11.1, and this lane runs 3.11.0",
		},
		{
			name: "the first release with the feature runs", lane: at("3.11.1"), server: Auth,
			feature: capability.GatewayBudgets, want: run,
		},
		{
			name: "an old release skips even where the server could never have the feature",
			lane: at("3.9.0"), server: Plain, feature: capability.Workspaces, want: skip,
			wantReason: "Workspaces: in MLflow since 3.10.0, and this lane runs 3.9.0",
		},
		{
			name: "workspaces on a server without them is a mistake in the test", lane: at("3.18.1"), server: Auth,
			feature: capability.Workspaces, want: fail,
			wantReason: `the test asks for a feature the server "auth" cannot have: Workspaces: the server must run with workspaces`,
		},
		{
			name: "access management without the auth app is a mistake in the test", lane: at("3.18.1"), server: Plain,
			feature: capability.Auth, want: fail,
			wantReason: `the test asks for a feature the server "plain" cannot have: Users, roles and permissions`,
		},
		{
			name: "a feature that is not in the table", lane: at("3.18.1"), server: Plain,
			feature: capability.Feature("prompts"), want: fail, wantReason: `"prompts" is not in the capability table`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, reason := useFeature(tc.lane, tc.server, tc.feature)
			if got != tc.want || !strings.Contains(reason, tc.wantReason) {
				t.Errorf("useFeature() = %d, %q; want %d and a reason with %q", got, reason, tc.want, tc.wantReason)
			}
		})
	}
}

func TestDeclared(t *testing.T) {
	t.Parallel()
	lane := Lane{Version: capability.Oldest(), Servers: Servers()}
	tests := []struct {
		server Server
		want   capability.ServerInfo
	}{
		{Plain, capability.ServerInfo{Version: capability.Oldest(), StoreType: "SqlStore", GatewayEnabled: true}},
		{Auth, capability.ServerInfo{
			Version: capability.Oldest(), StoreType: "SqlStore", GatewayEnabled: true,
			AuthEnabled: true, CurrentUser: "admin", IsAdmin: true,
		}},
		{AuthWS, capability.ServerInfo{
			Version: capability.Oldest(), StoreType: "SqlStore", GatewayEnabled: true, WorkspacesEnabled: true,
			AuthEnabled: true, CurrentUser: "admin", IsAdmin: true,
		}},
		// The same to the provider: no answer of a server says which
		// database it uses.
		{AuthWSPG, capability.ServerInfo{
			Version: capability.Oldest(), StoreType: "SqlStore", GatewayEnabled: true, WorkspacesEnabled: true,
			AuthEnabled: true, CurrentUser: "admin", IsAdmin: true,
		}},
	}
	if len(tests) != len(Servers()) {
		t.Errorf("the test knows %d servers and the package %d", len(tests), len(Servers()))
	}
	for _, tc := range tests {
		if got := lane.declared(tc.server); got != tc.want {
			t.Errorf("declared(%s) =\n  %+v\nwant\n  %+v", tc.server, got, tc.want)
		}
	}
}

// fakeServer answers the three questions of verify the way a test server
// of the given kind does.
func fakeServer(t *testing.T, authApp, workspaces, healthy bool) string {
	t.Helper()
	return fakeServerOn(t, authApp, workspaces, healthy, storesAnyName)
}

// database is what the database of a fake server does with a name too
// long for its column.
type database int

const (
	// storesAnyName is SQLite: the name is stored.
	storesAnyName database = iota
	// strict is PostgreSQL: the name is refused.
	strict
	// storedBefore is SQLite when it is asked a second time: the first
	// question stored the name, and now the name is taken. That is a 400
	// as well, and must not pass for the refusal of a strict database.
	storedBefore
)

// fakeServerOn is fakeServer with a choice of database.
func fakeServerOn(t *testing.T, authApp, workspaces, healthy bool, names database) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _, withCredentials := r.BasicAuth()
		switch {
		case r.URL.Path == "/api/2.0/mlflow/experiments/create" && (withCredentials || !authApp):
			var sent struct {
				Name string `json:"name"`
			}
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&sent) != nil || len(sent.Name) != 257 {
				w.WriteHeader(http.StatusTeapot)
				return
			}
			switch names {
			case strict:
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprint(w, `{"error_code": "BAD_REQUEST", "message": "(psycopg.errors.StringDataRightTruncation) `+
					`value too long for type character varying(256)"}`)
			case storedBefore:
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprint(w, `{"error_code": "RESOURCE_ALREADY_EXISTS", "message": "Experiment(name=nnn) already `+
					`exists. Error: (sqlite3.IntegrityError) UNIQUE constraint failed: experiments.workspace, experiments.name"}`)
			default:
				_, _ = fmt.Fprint(w, `{"experiment_id": "1"}`)
			}
		case r.URL.Path == "/health" && healthy:
			_, _ = fmt.Fprint(w, "OK")
		case r.URL.Path == "/health":
			w.WriteHeader(http.StatusServiceUnavailable)
		case authApp && !withCredentials:
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/version":
			_, _ = fmt.Fprint(w, "3.18.1")
		case r.URL.Path == "/api/3.0/mlflow/server-info":
			_, _ = fmt.Fprintf(w, `{"store_type":"SqlStore","workspaces_enabled":%t}`, workspaces)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// TestVerify is the rule against silent skips at work: a declared server
// that is something else than its name says is an error, whichever way it
// differs.
func TestVerify(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                         string
		server                       Server
		authApp, workspaces, healthy bool
		// names is what the database does with a name that does not fit
		// its column.
		names   database
		address string // overrides the fake server
		wantErr string
	}{
		{name: "plain is plain", server: Plain, healthy: true},
		{name: "auth is auth", server: Auth, authApp: true, healthy: true},
		{name: "authws is authws", server: AuthWS, authApp: true, workspaces: true, healthy: true},
		{name: "authws-pg is authws-pg", server: AuthWSPG, authApp: true, workspaces: true, healthy: true, names: strict},
		{
			// The tests that run only there are about limits SQLite does
			// not have; on SQLite they would pass without proving it.
			name: "authws-pg started on a database that stores a name too long for its column", server: AuthWSPG,
			authApp: true, workspaces: true, healthy: true,
			wantErr: "the server is not what its name promises: an experiment name of 257 characters is answered " +
				`with 200 {"experiment_id": "1"}`,
		},
		{
			// The question before stored the name. Every test after the
			// first would otherwise take the server for a strict one.
			name:   "authws-pg on such a database, asked again: the name is taken, which is no refusal of its length",
			server: AuthWSPG, authApp: true, workspaces: true, healthy: true, names: storedBefore,
			wantErr: "the server is not what its name promises: an experiment name of 257 characters is answered " +
				`with 400 {"error_code": "RESOURCE_ALREADY_EXISTS"`,
		},
		{
			name: "authws-pg started without workspaces", server: AuthWSPG, authApp: true, healthy: true, names: strict,
			wantErr: "the server is not what its name promises: it reports workspaces_enabled = false",
		},
		{
			name: "authws-pg started without its auth app", server: AuthWSPG, workspaces: true, healthy: true, names: strict,
			wantErr: "the server is not what its name promises: GET /version without credentials is answered with 200, want 401",
		},
		{
			// The other servers are not asked: on SQLite the question
			// would leave an experiment behind.
			name: "authws on a strict database is not asked about it", server: AuthWS, authApp: true, workspaces: true,
			healthy: true, names: strict,
		},
		{
			name: "auth started without its auth app", server: Auth, healthy: true,
			wantErr: "the server is not what its name promises: GET /version without credentials is answered with 200, want 401",
		},
		{
			name: "authws started without its auth app", server: AuthWS, workspaces: true, healthy: true,
			wantErr: "the server is not what its name promises: GET /version without credentials is answered with 200, want 401",
		},
		{
			name: "authws started without workspaces", server: AuthWS, authApp: true, healthy: true,
			wantErr: "the server is not what its name promises: it reports workspaces_enabled = false",
		},
		{
			name: "plain with an auth app", server: Plain, authApp: true, healthy: true,
			wantErr: "the server is not what its name promises: GET /version without credentials is answered with 401, want 200",
		},
		{
			name: "plain with workspaces", server: Plain, workspaces: true, healthy: true,
			wantErr: "the server is not what its name promises: it reports workspaces_enabled = true",
		},
		{
			name: "auth with workspaces", server: Auth, authApp: true, workspaces: true, healthy: true,
			wantErr: "the server is not what its name promises: it reports workspaces_enabled = true",
		},
		{name: "not healthy", server: Plain, wantErr: "GET /health: status 503"},
		{name: "nothing listens", server: Plain, address: nothingListens, wantErr: "is the server running?"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			address := tc.address
			if address == "" {
				address = fakeServerOn(t, tc.authApp, tc.workspaces, tc.healthy, tc.names)
			}
			err := verify(t.Context(), tc.server, address)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("verify() = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("verify() = %v, want an error with %q", err, tc.wantErr)
			}
		})
	}
}

// nothingListens is an address that refuses every connection: a port only
// root can bind. The port of a test server that was closed will not do,
// because the next server a parallel test starts may get it.
const nothingListens = "http://127.0.0.1:1"

// stopped is what the stand-in for a test panics with where a real test
// would stop.
type stopped struct{}

// standInT records what the rules did to a test. Like a *testing.T it does
// not return from Skip and Fatal.
type standInT struct {
	ctx     context.Context
	skipped string
	failed  string
}

func (s *standInT) Helper()                  {}
func (s *standInT) Context() context.Context { return s.ctx }

func (s *standInT) Skip(args ...any) {
	s.skipped = fmt.Sprint(args...)
	panic(stopped{})
}

func (s *standInT) Fatal(args ...any) {
	s.failed = fmt.Sprint(args...)
	panic(stopped{})
}

// outcome runs a rule against a stand-in for a test and reports what
// became of that test.
func outcome(t *testing.T, rule func(t tb)) (decision verdict, reason string) {
	t.Helper()
	standIn := &standInT{ctx: t.Context()}
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				if _, ok := recovered.(stopped); !ok {
					panic(recovered)
				}
			}
		}()
		rule(standIn)
	}()
	switch {
	case standIn.failed != "" && standIn.skipped != "":
		t.Fatalf("the test was both failed (%s) and skipped (%s)", standIn.failed, standIn.skipped)
	case standIn.failed != "":
		return fail, standIn.failed
	case standIn.skipped != "":
		return skip, standIn.skipped
	}
	return run, ""
}

// TestUse is the last step of the rule against silent skips: what Use does
// to the test, not only what it decides. In a lane that declares a server,
// nothing about that server may end in a skip.
func TestUse(t *testing.T) {
	t.Parallel()
	const version = "3.18.1"
	running := fakeServer(t, true, false, true)
	withoutAuthApp := fakeServer(t, false, false, true)
	unhealthy := fakeServer(t, true, false, false)

	tests := []struct {
		name string
		env  map[string]string
		want verdict
		// wantReason is part of what the test is told.
		wantReason string
		// wantAsked is whether the server must have been asked what it is.
		wantAsked bool
	}{
		{
			name: "not an acceptance run",
			env:  map[string]string{envVersion: version, envServers: "auth", "MLFLOW_ACC_AUTH_URL": running},
			want: skip, wantReason: "TF_ACC=1",
		},
		{
			name: "an acceptance run that declares nothing",
			env:  map[string]string{envEnabled: "1", "MLFLOW_ACC_AUTH_URL": running},
			want: fail, wantReason: "MLFLOW_VERSION must be the MLflow release of the test servers",
		},
		{
			name: "an acceptance run that declares no servers",
			env:  map[string]string{envEnabled: "1", envVersion: version, "MLFLOW_ACC_AUTH_URL": running},
			want: fail, wantReason: "MLFLOW_ACC_SERVERS must list the test servers",
		},
		{
			name: "the lane has other servers",
			env:  map[string]string{envEnabled: "1", envVersion: version, envServers: "plain", "MLFLOW_ACC_AUTH_URL": running},
			want: skip, wantReason: `this lane does not have the server "auth"`,
		},
		{
			name: "declared, and its address is not set",
			env:  map[string]string{envEnabled: "1", envVersion: version, envServers: "plain,auth"},
			want: fail, wantReason: `the lane declares the server "auth", but MLFLOW_ACC_AUTH_URL is not set`,
		},
		{
			name: "declared, and its address is only a slash",
			env:  map[string]string{envEnabled: "1", envVersion: version, envServers: "auth", "MLFLOW_ACC_AUTH_URL": "/"},
			want: fail, wantReason: "MLFLOW_ACC_AUTH_URL is not set",
		},
		{
			name: "declared, and it is not running",
			env:  map[string]string{envEnabled: "1", envVersion: version, envServers: "auth", "MLFLOW_ACC_AUTH_URL": nothingListens},
			want: fail, wantReason: `the lane declares the server "auth" at ` + nothingListens + ": GET /health",
			wantAsked: true,
		},
		{
			name: "declared, and it is not healthy",
			env:  map[string]string{envEnabled: "1", envVersion: version, envServers: "auth", "MLFLOW_ACC_AUTH_URL": unhealthy},
			want: fail, wantReason: "GET /health: status 503; is the server running?", wantAsked: true,
		},
		{
			name: "declared, and it started without its auth app",
			env:  map[string]string{envEnabled: "1", envVersion: version, envServers: "auth", "MLFLOW_ACC_AUTH_URL": withoutAuthApp},
			want: fail, wantReason: "the server is not what its name promises", wantAsked: true,
		},
		{
			name: "declared and what it claims",
			env:  map[string]string{envEnabled: "1", envVersion: version, envServers: "plain,auth", "MLFLOW_ACC_AUTH_URL": running + "/"},
			want: run, wantAsked: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			asked := 0
			check := func(ctx context.Context, server Server, address string) error {
				asked++
				return verify(ctx, server, address)
			}
			var target Target
			got, reason := outcome(t, func(t tb) { target = use(t, inEnvironment(tc.env), check, Auth) })
			if got != tc.want || !strings.Contains(reason, tc.wantReason) {
				t.Fatalf("the test: verdict %d, %q; want verdict %d and a reason with %q", got, reason, tc.want, tc.wantReason)
			}
			if (asked == 1) != tc.wantAsked || asked > 1 {
				t.Errorf("the server was asked what it is %d times, want asked: %t", asked, tc.wantAsked)
			}
			if tc.want != run {
				return
			}
			want := Target{Server: Auth, URL: running, Declared: capability.ServerInfo{
				Version: capability.Newest(), StoreType: "SqlStore", GatewayEnabled: true,
				AuthEnabled: true, CurrentUser: "admin", IsAdmin: true,
			}}
			if target != want {
				t.Errorf("Use() =\n  %+v\nwant\n  %+v", target, want)
			}
		})
	}
}

func TestRequires(t *testing.T) {
	t.Parallel()
	lane := func(version string) map[string]string {
		return map[string]string{envEnabled: "1", envVersion: version, envServers: "plain,auth,authws"}
	}
	tests := []struct {
		name       string
		env        map[string]string
		server     Server
		features   []capability.Feature
		want       verdict
		wantReason string
	}{
		{name: "the server has the feature", env: lane("3.18.1"), server: AuthWS, features: []capability.Feature{capability.Workspaces}, want: run},
		{name: "no feature asked for", env: lane("3.18.1"), server: Plain, want: run},
		{
			name: "a release older than the feature", env: lane("3.11.0"), server: Auth,
			features: []capability.Feature{capability.Tracking, capability.GatewayBudgets},
			want:     skip, wantReason: "in MLflow since 3.11.1, and this lane runs 3.11.0",
		},
		{
			name: "a feature the server cannot have", env: lane("3.18.1"), server: Auth,
			features: []capability.Feature{capability.Tracking, capability.Workspaces},
			want:     fail, wantReason: `the test asks for a feature the server "auth" cannot have`,
		},
		{
			// The release is looked at first: on a lane that old the test
			// has nothing to run against, whatever else is wrong with it.
			name: "a release older than a feature the server could not have either", env: lane("3.11.0"), server: Plain,
			features: []capability.Feature{capability.Auth, capability.GatewayBudgets},
			want:     skip, wantReason: "Users, roles and permissions: in MLflow since 3.13.0",
		},
		{
			name: "a run that declares nothing", env: map[string]string{envEnabled: "1"}, server: Plain,
			features: []capability.Feature{capability.Tracking},
			want:     fail, wantReason: "the lane is not declared: MLFLOW_VERSION must be",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, reason := outcome(t, func(t tb) { requires(t, inEnvironment(tc.env), Target{Server: tc.server}, tc.features...) })
			if got != tc.want || !strings.Contains(reason, tc.wantReason) {
				t.Errorf("the test: verdict %d, %q; want verdict %d and a reason with %q", got, reason, tc.want, tc.wantReason)
			}
		})
	}
}

func TestDeclaredLane(t *testing.T) {
	t.Parallel()
	var lane Lane
	got, reason := outcome(t, func(t tb) {
		lane = declaredLane(t, inEnvironment(map[string]string{envVersion: "3.15.2", envServers: "plain,authws"}))
	})
	if got != run || lane.Version.String() != "3.15.2" || fmt.Sprint(lane.Servers) != "[plain authws]" {
		t.Errorf("declaredLane() = %+v, verdict %d %q", lane, got, reason)
	}
	// Never a skip: a run that declares nothing would skip everything.
	got, reason = outcome(t, func(t tb) { declaredLane(t, inEnvironment(map[string]string{envVersion: "3.15.2"})) })
	if got != fail || !strings.Contains(reason, "the lane is not declared: MLFLOW_ACC_SERVERS must list the test servers") {
		t.Errorf("without a declaration: verdict %d, %q; want a failure", got, reason)
	}
}

func TestEnabled(t *testing.T) {
	t.Parallel()
	if !enabled(inEnvironment(map[string]string{envEnabled: "1"})) {
		t.Error("enabled() = false with TF_ACC=1: every acceptance test would skip")
	}
	if enabled(inEnvironment(nil)) {
		t.Error("enabled() = true without TF_ACC: the unit tests would look for the test servers")
	}
}

func TestRecorded(t *testing.T) {
	t.Parallel()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, r.URL.Path)
	}))
	t.Cleanup(upstream.Close)

	target, paths := Target{Server: AuthWS, URL: upstream.URL + "/mlflow"}.Recorded(t)
	if !strings.HasSuffix(target.URL, "/mlflow") || strings.HasPrefix(target.URL, upstream.URL) || target.Server != AuthWS {
		t.Fatalf("Recorded() = %+v, want another address with the same prefix", target)
	}
	for _, path := range []string{"/mlflow/version", "/mlflow//api/2.0/mlflow/x"} {
		_, body, err := get(t.Context(), strings.TrimSuffix(target.URL, "/mlflow")+path, false)
		if err != nil {
			t.Fatal(err)
		}
		if string(body) != path {
			t.Errorf("the server behind the proxy saw %q, want %q", body, path)
		}
	}
	if got := paths(); fmt.Sprint(got) != "[/mlflow/version /mlflow//api/2.0/mlflow/x]" {
		t.Errorf("recorded paths = %v", got)
	}
}

// The proxy of Sent hands the body on as it came, and keeps a copy, with
// the name the sender gave itself.
func TestSent(t *testing.T) {
	t.Parallel()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_, _ = fmt.Fprintf(w, "%s %s %s", r.Method, r.URL.Path, body)
	}))
	t.Cleanup(upstream.Close)

	target, sent := Target{Server: Plain, URL: upstream.URL}.Sent(t)
	const body = `{"secret_id":"s-1","secret_value":{"api_key":"a value"}}`
	for _, call := range []struct{ method, path, body, agent string }{
		{http.MethodGet, "/api/3.0/mlflow/gateway/secrets/get", "", "terraform-provider-mlflow/0.1.0"},
		{http.MethodPost, "/api/3.0/mlflow/gateway/secrets/update", body, "terraform-provider-mlflow/acctest"},
	} {
		request, err := http.NewRequestWithContext(t.Context(), call.method, target.URL+call.path, strings.NewReader(call.body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("User-Agent", call.agent)
		response, err := plainHTTP.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		answer, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if want := call.method + " " + call.path + " " + call.body; err != nil || string(answer) != want {
			t.Errorf("the server behind the proxy saw %q, %v; want %q", answer, err, want)
		}
	}
	want := []Request{
		{Method: http.MethodGet, Path: "/api/3.0/mlflow/gateway/secrets/get", Agent: "terraform-provider-mlflow/0.1.0"},
		{
			Method: http.MethodPost, Path: "/api/3.0/mlflow/gateway/secrets/update", Body: body,
			Agent: "terraform-provider-mlflow/acctest",
		},
	}
	if got := sent(); !slices.Equal(got, want) {
		t.Errorf("Sent() recorded %+v, want %+v", got, want)
	}
}

// A server that is started later answers nothing of its own until then:
// what arrives before is answered by the proxy and never reaches it.
func TestStartedLater(t *testing.T) {
	t.Parallel()
	var reached atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		_, _ = fmt.Fprint(w, r.URL.Path)
	}))
	t.Cleanup(upstream.Close)

	target, start := Target{Server: AuthWS, URL: upstream.URL + "/mlflow"}.StartedLater(t)
	if !strings.HasSuffix(target.URL, "/mlflow") || strings.HasPrefix(target.URL, upstream.URL) || target.Server != AuthWS {
		t.Fatalf("StartedLater() = %+v, want another address with the same prefix", target)
	}
	status, _, err := get(t.Context(), target.URL+"/version", false)
	if err != nil || status != http.StatusBadGateway || reached.Load() != 0 {
		t.Fatalf("before the start: status %d, %v, and the server was reached %d times; want 502 and never",
			status, err, reached.Load())
	}
	start()
	status, body, err := get(t.Context(), target.URL+"/version", false)
	if err != nil || status != http.StatusOK || string(body) != "/mlflow/version" || reached.Load() != 1 {
		t.Fatalf("after the start: status %d, %q, %v, and the server was reached %d times; want its answer",
			status, body, err, reached.Load())
	}
}

func TestCheckResults(t *testing.T) {
	t.Parallel()
	block := func(name string, status tfjson.CheckStatus) tfjson.CheckResultStatic {
		return tfjson.CheckResultStatic{
			Address: tfjson.CheckStaticAddress{Kind: tfjson.CheckKindCheckBlock, Name: name}, Status: status,
		}
	}
	tests := []struct {
		name    string
		state   *tfjson.State
		names   []string
		wantErr string
	}{
		{name: "passes", state: &tfjson.State{Checks: []tfjson.CheckResultStatic{block("is_admin", "pass")}}, names: []string{"is_admin"}},
		{
			name:  "fails",
			state: &tfjson.State{Checks: []tfjson.CheckResultStatic{block("is_admin", "fail")}}, names: []string{"is_admin"},
			wantErr: `the check block "is_admin" has the status "fail", want "pass"`,
		},
		{
			name:  "another check block fails",
			state: &tfjson.State{Checks: []tfjson.CheckResultStatic{block("is_admin", "pass"), block("other", "unknown")}},
			names: []string{"is_admin"}, wantErr: `the check block "other" has the status "unknown"`,
		},
		{
			name:  "the named check block is not there",
			state: &tfjson.State{Checks: []tfjson.CheckResultStatic{block("other", "pass")}}, names: []string{"is_admin"},
			wantErr: `the state has no result for the check block "is_admin"; it has results for [other]`,
		},
		{
			// A failed condition of a resource is an error of the run already.
			name: "results that are not check blocks are not counted",
			state: &tfjson.State{Checks: []tfjson.CheckResultStatic{{
				Address: tfjson.CheckStaticAddress{Kind: tfjson.CheckKindResource, Name: "is_admin"}, Status: "pass",
			}}},
			names: []string{"is_admin"}, wantErr: `no result for the check block "is_admin"`,
		},
		{name: "no results at all", state: &tfjson.State{}, names: []string{"is_admin"}, wantErr: "no result for the check block"},
		{name: "no state", names: []string{"is_admin"}, wantErr: "there is no state"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := checkResults(tc.state, tc.names)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("checkResults() = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("checkResults() = %v, want an error with %q", err, tc.wantErr)
			}
		})
	}
}

func TestProviderBlock(t *testing.T) {
	t.Parallel()
	plain := Target{Server: Plain, URL: "http://127.0.0.1:5001"}
	if got, want := plain.ProviderConfig(), "provider \"mlflow\" {\n  tracking_uri = \"http://127.0.0.1:5001\"\n}\n"; got != want {
		t.Errorf("ProviderConfig() of plain =\n%s\nwant\n%s", got, want)
	}
	auth := Target{Server: Auth, URL: "http://127.0.0.1:5002"}
	want := "provider \"mlflow\" {\n  tracking_uri = \"http://127.0.0.1:5002\"\n" +
		"  username = \"admin\"\n  password = \"admin-password-1234\"\n}\n"
	if got := auth.ProviderConfig(); got != want {
		t.Errorf("ProviderConfig() of auth =\n%s\nwant\n%s", got, want)
	}
	if got := auth.ProviderConfigAs("bob", `pass"word`); !strings.Contains(got, `username = "bob"`) ||
		!strings.Contains(got, `password = "pass\"word"`) {
		t.Errorf("ProviderConfigAs() = %s", got)
	}
}

func TestErrorPattern(t *testing.T) {
	t.Parallel()
	pattern := ErrorPattern(`rejected the password of user "admin" (really)`)
	wrapped := "│ the MLflow server rejected the\n│ password   of user\n│ \"admin\" (really): GET"
	if !pattern.MatchString(wrapped) {
		t.Errorf("the pattern %s does not match the wrapped sentence", pattern)
	}
	if pattern.MatchString(`rejected the password of user "adminX (really)`) {
		t.Error("the pattern matches another sentence")
	}
}

func TestRandomName(t *testing.T) {
	t.Parallel()
	first, second := RandomName("user"), RandomName("user")
	if first == second || !strings.HasPrefix(first, "tfacc-user-") || len(first) != len("tfacc-user-")+10 {
		t.Errorf("RandomName() = %q, then %q", first, second)
	}
}

// What each name promises, and the variable its address comes in. The
// second is what hack/testacc.sh has to set; a name with a dash in it
// cannot be part of a variable's as it is.
func TestServers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		server                     Server
		auth, workspaces, strictDB bool
		// everyLogin is an auth app that checks every request.
		everyLogin bool
		variable   string
	}{
		{server: Plain, variable: "MLFLOW_ACC_PLAIN_URL"},
		{server: Auth, auth: true, variable: "MLFLOW_ACC_AUTH_URL"},
		{server: AuthWS, auth: true, workspaces: true, variable: "MLFLOW_ACC_AUTHWS_URL"},
		{
			server: AuthWSPG, auth: true, workspaces: true, strictDB: true, everyLogin: true,
			variable: "MLFLOW_ACC_AUTHWS_PG_URL",
		},
	}
	if len(tests) != len(Servers()) {
		t.Errorf("the test knows %d servers and the package %d", len(tests), len(Servers()))
	}
	for _, tc := range tests {
		if tc.server.HasAuth() != tc.auth || tc.server.HasWorkspaces() != tc.workspaces ||
			tc.server.EnforcesLimits() != tc.strictDB {
			t.Errorf("%s promises auth: %t, workspaces: %t, a strict database: %t; want %t, %t, %t", tc.server,
				tc.server.HasAuth(), tc.server.HasWorkspaces(), tc.server.EnforcesLimits(), tc.auth, tc.workspaces, tc.strictDB)
		}
		if got := tc.server.ChecksEveryLogin(); got != tc.everyLogin {
			t.Errorf("%s promises an auth app that checks every request: %t, want %t", tc.server, got, tc.everyLogin)
		}
		if got := tc.server.urlVariable(); got != tc.variable {
			t.Errorf("the address of %s comes in %s, want %s", tc.server, got, tc.variable)
		}
	}
}

func TestRepositoryRoot(t *testing.T) {
	t.Parallel()
	root := repositoryRoot(t)
	for _, file := range []string{"go.mod", "hack/server.sh"} {
		if _, err := os.Stat(filepath.Join(root, file)); err != nil {
			t.Errorf("repositoryRoot() = %s, which has no %s: %v", root, file, err)
		}
	}
}

// The pattern fails for what a database says in front of its statement,
// which is what is left of the server's message once the client has cut the
// statement off: each of the recorded answers about a name that is taken
// has it, for SQLite and for the two drivers of PostgreSQL.
func TestErrorPatternWithoutDatabase(t *testing.T) {
	t.Parallel()
	const sentence = "A workspace named \"team-a\" already exists on the server."
	pattern := ErrorPatternWithoutDatabase(sentence)
	framed := "Error: The workspace already exists\n\n  with mlflow_workspace.this,\n  on main.tf line 12, in resource " +
		"\"mlflow_workspace\" \"this\":\n  12: resource \"mlflow_workspace\" \"this\" {\n\n│ A workspace named\n│ \"team-a\" already " +
		"exists on the server. To manage this one, import it:\n\n  terraform import mlflow_workspace.<name> team-a\n"
	if !pattern.MatchString(framed) {
		t.Errorf("the pattern does not match the error as a CLI prints it:\n%s", framed)
	}
	if pattern.MatchString(strings.Replace(framed, "exists on the server", "is on the server", 1)) {
		t.Error("the pattern matches an output without its sentence")
	}
	for _, file := range []string{
		"workspace-already-exists.json", "already-exists.json", "experiment-already-exists-postgres.json",
		"gateway-endpoint-name-taken-postgres-3.14.0.json",
	} {
		recorded, err := os.ReadFile(filepath.Join(repositoryRoot(t), "internal", "client", "testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		var answer struct {
			Message string `json:"message"`
		}
		if err := json.Unmarshal(recorded, &answer); err != nil {
			t.Fatal(err)
		}
		// As the client cuts the message, and whole.
		said, _, _ := strings.Cut(answer.Message, "[SQL")
		for name, words := range map[string]string{"cut before its statement": said, "whole": answer.Message} {
			if strings.TrimSpace(words) == "" {
				t.Fatalf("%s: the message of the server is empty; the test would prove nothing", file)
			}
			if pattern.MatchString(framed + "\nThe server said: " + words) {
				t.Errorf("%s, %s: the pattern matches an output with the words of the database:\n%s", file, name, words)
			}
			if pattern.MatchString(words + "\n" + framed) {
				t.Errorf("%s, %s: the pattern matches an output that starts with the words of the database", file, name)
			}
		}
	}
}

func TestErrorPatternWithoutSQL(t *testing.T) {
	t.Parallel()
	pattern := ErrorPatternWithoutSQL("The name is in use")
	const statement = "\n[SQL: UPDATE experiments SET name=? WHERE experiments.experiment_id = ?]\n[parameters: ('x', 1)]"
	tests := []struct {
		name   string
		output string
		want   bool
	}{
		{name: "the sentence", output: "Error: The name is in use", want: true},
		{name: "the sentence, wrapped and framed", output: "│ Error: The name\n│ is  in use\n│\n│ [detail] and more", want: true},
		{name: "another sentence", output: "Error: The name is free"},
		{name: "the statement after the sentence", output: "Error: The name is in use" + statement},
		{name: "the statement before the sentence", output: "(sqlite3.IntegrityError)" + statement + "\nError: The name is in use"},
		{name: "the statement right after the sentence", output: "Error: The name is in use[SQL: x]"},
		{name: "only the statement", output: statement},
	}
	for _, tc := range tests {
		if got := pattern.MatchString(tc.output); got != tc.want {
			t.Errorf("%s: the pattern matches: %t, want %t", tc.name, got, tc.want)
		}
	}
}
