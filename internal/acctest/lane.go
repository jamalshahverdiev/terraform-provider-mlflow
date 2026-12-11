// Package acctest is what the acceptance tests share: which test servers
// the run has, provider blocks for them, a second client to ask the server
// directly, and the rules for when a test may skip.
//
// A run of the acceptance tests is a lane. It declares the MLflow release
// of its servers (MLFLOW_VERSION) and which servers it has
// (MLFLOW_ACC_SERVERS). Tests trust the declaration, not the servers: a
// server that is declared and is missing, unreachable or not what its name
// says fails the test. Without that rule a server that did not start, or
// started without its auth app, would turn the tests into skips and the
// run green.
package acctest

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

// The environment of a lane. hack/testacc.sh sets all of it.
const (
	envEnabled = "TF_ACC"
	envVersion = "MLFLOW_VERSION"
	envServers = "MLFLOW_ACC_SERVERS"
)

// Server names one of the test servers of test/server/compose.yaml.
type Server string

// The test servers. Each name is a promise about the server behind it.
const (
	// Plain runs without authentication and without workspaces.
	Plain Server = "plain"
	// Auth runs the basic-auth app.
	Auth Server = "auth"
	// AuthWS runs the basic-auth app with workspaces, under a static
	// prefix: its address has a path.
	AuthWS Server = "authws"
	// AuthWSPG runs the basic-auth app with workspaces on PostgreSQL. The
	// other three keep their data in SQLite, which stores what does not
	// fit a column; this one refuses it, as the databases of real
	// installations do.
	AuthWSPG Server = "authws-pg"
)

// Servers returns every test server, in the order a lane names them. A
// test of the repository holds the scripts, the Makefile and the compose
// file to this list.
func Servers() []Server {
	return []Server{Plain, Auth, AuthWS, AuthWSPG}
}

// HasAuth reports whether the name promises the basic-auth app.
func (s Server) HasAuth() bool {
	return s == Auth || s == AuthWS || s == AuthWSPG
}

// HasWorkspaces reports whether the name promises workspaces.
func (s Server) HasWorkspaces() bool {
	return s == AuthWS || s == AuthWSPG
}

// EnforcesLimits reports whether the name promises a database that refuses
// a value too long for its column, which SQLite stores.
func (s Server) EnforcesLimits() bool {
	return s == AuthWSPG
}

// ChecksEveryLogin reports whether the name promises an auth app that
// checks the credentials of every request, as MLflow does by default. The
// other servers with the app keep a checked password for a minute, which
// spares the tests 0.2 s a request, and with that switched on MLflow
// answers a Bearer token with a 500 where it should refuse it. A test of
// credentials the app does not accept runs against this server.
func (s Server) ChecksEveryLogin() bool {
	return s == AuthWSPG
}

// urlVariable is the environment variable with the address of the server.
// The dash of a server's name cannot be part of a variable's.
func (s Server) urlVariable() string {
	return "MLFLOW_ACC_" + strings.ToUpper(strings.ReplaceAll(string(s), "-", "_")) + "_URL"
}

// The administrator of the auth servers, as test/server/basic_auth.ini
// creates it.
const (
	AdminUsername = "admin"
	AdminPassword = "admin-password-1234"
)

// Lane is what a run of the acceptance tests declares about itself.
type Lane struct {
	Version capability.Version
	Servers []Server
}

// readLane reads the declaration. Under TF_ACC a run without one is an
// error: with nothing declared every test would have a reason to skip.
func readLane(getenv environment) (Lane, error) {
	var lane Lane
	version, err := capability.ParseVersion(getenv(envVersion))
	if err != nil {
		return lane, fmt.Errorf("%s must be the MLflow release of the test servers: %w", envVersion, err)
	}
	lane.Version = version

	declared := getenv(envServers)
	if strings.TrimSpace(declared) == "" {
		return lane, fmt.Errorf("%s must list the test servers of this run, for example plain,auth,authws,authws-pg",
			envServers)
	}
	for name := range strings.SplitSeq(declared, ",") {
		server := Server(strings.TrimSpace(name))
		switch {
		case !slices.Contains(Servers(), server):
			return lane, fmt.Errorf("%s names %q, which is not one of %v", envServers, name, Servers())
		case slices.Contains(lane.Servers, server):
			return lane, fmt.Errorf("%s names %q twice", envServers, name)
		}
		lane.Servers = append(lane.Servers, server)
	}
	return lane, nil
}

// declares reports whether the lane has the server.
func (l Lane) declares(server Server) bool {
	return slices.Contains(l.Servers, server)
}

// declared returns what the server has to be, by the declaration alone:
// the release of the lane and what the name of the server promises. The
// compose file gives every server a database and the administrator.
func (l Lane) declared(server Server) capability.ServerInfo {
	info := capability.ServerInfo{
		Version:           l.Version,
		StoreType:         capability.SQLStore,
		GatewayEnabled:    true,
		WorkspacesEnabled: server.HasWorkspaces(),
		AuthEnabled:       server.HasAuth(),
	}
	if server.HasAuth() {
		info.CurrentUser, info.IsAdmin = AdminUsername, true
	}
	return info
}

// verdict is what a test does about a requirement.
type verdict int

const (
	run verdict = iota
	skip
	fail
)

// useServer decides whether a test for a server runs.
func useServer(enabled bool, lane Lane, laneErr error, server Server) (verdict, string) {
	switch {
	case !enabled:
		return skip, "acceptance tests run with " + envEnabled + "=1 against the test servers; use make testacc"
	case laneErr != nil:
		return fail, laneErr.Error()
	case !lane.declares(server):
		return skip, fmt.Sprintf("this lane does not have the server %q (%s lists %v)", server, envServers, lane.Servers)
	default:
		return run, ""
	}
}

// useFeature decides whether a test of a feature runs on a server of the
// lane. Only a release older than the feature is a reason to skip, and that
// is read from the declared release and the capability table: asking the
// server would let a broken detection skip the tests that prove it broken.
// A server that lacks the feature by its kind is a mistake in the test.
func useFeature(lane Lane, server Server, feature capability.Feature) (verdict, string) {
	row, ok := capability.Lookup(feature)
	if !ok {
		return fail, fmt.Sprintf("%q is not in the capability table", feature)
	}
	if lane.Version.Less(row.Since) {
		return skip, fmt.Sprintf("%s: in MLflow since %s, and this lane runs %s", row.Label, row.Since, lane.Version)
	}
	if err := capability.Check(lane.declared(server), feature); err != nil {
		return fail, fmt.Sprintf("the test asks for a feature the server %q cannot have: %v", server, err)
	}
	return run, ""
}
