package provider

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const (
	workspaceType = "mlflow_workspace"

	// The workspace of the recorded answers.
	probeWorkspace = "probe-ws"

	workspacesRoute      = "/api/3.0/mlflow/workspaces"
	workspaceCreateRoute = "POST " + workspacesRoute
	workspaceGetRoute    = "GET " + workspacesRoute + "/" + probeWorkspace
	workspaceUpdateRoute = "PATCH " + workspacesRoute + "/" + probeWorkspace
	workspaceDeleteRoute = "DELETE " + workspacesRoute + "/" + probeWorkspace

	experimentsSearchRoute = "POST /api/2.0/mlflow/experiments/search"
	modelsSearchRoute      = "GET /api/2.0/mlflow/registered-models/search"
	datasetsSearchRoute    = "POST /api/3.0/mlflow/datasets/search"

	workspaceRead   = "3.0:workspaces/" + probeWorkspace
	workspaceCreate = `POST 3.0:workspaces {"name":"probe-ws"}`
	restrict        = "DELETE 3.0:workspaces/" + probeWorkspace + "?mode=RESTRICT"
	setDefault      = "DELETE 3.0:workspaces/" + probeWorkspace + "?mode=SET_DEFAULT"
	cascade         = "DELETE 3.0:workspaces/" + probeWorkspace + "?mode=CASCADE"
)

// The requests of a look into the workspace of the recorded answers, in
// the order the provider sends them.
var (
	lookForExperiments = `POST experiments/search {"max_results":1000,"view_type":"ALL"} [in probe-ws]`
	lookForTheRest     = []string{
		"registered-models/search?max_results=1000 [in probe-ws]",
		"registered-models/search?filter=tags.%60mlflow.prompt.is_prompt%60+%3D+%27true%27&max_results=1000 [in probe-ws]",
		`POST 3.0:datasets/search {"max_results":1000} [in probe-ws]`,
		"webhooks?max_results=1000 [in probe-ws]",
		"3.0:gateway/secrets/list [in probe-ws]",
		"3.0:gateway/model-definitions/list [in probe-ws]",
		"3.0:gateway/endpoints/list [in probe-ws]",
		"3.0:gateway/budgets/list?max_results=1000 [in probe-ws]",
		"3.0:gateway/guardrails/list?max_results=1000 [in probe-ws]",
		"3.0:mcp-servers?max_results=1000 [in probe-ws]",
		"3.0:skills?max_results=1000 [in probe-ws]",
	}
)

// The lists of what a workspace keeps and the provider does not manage.
const (
	guardrailListRoute = "GET /api/3.0/mlflow/gateway/guardrails/list"
	mcpServerListRoute = "GET /api/3.0/mlflow/mcp-servers"
	skillListRoute     = "GET /api/3.0/mlflow/skills"
)

// asked is what the server was asked about one deleted experiment: whether
// it holds a run, a trace or a logged model.
func askedWhatItHolds(id string) []string {
	return []string{
		`POST runs/search {"experiment_ids":["` + id + `"],"max_results":1,"run_view_type":"ALL"} [in probe-ws]`,
		`POST 3.0:traces/search {"locations":[{"type":"MLFLOW_EXPERIMENT","mlflow_experiment":{"experiment_id":"` + id +
			`"}}],"max_results":1} [in probe-ws]`,
		`POST logged-models/search {"experiment_ids":["` + id + `"],"max_results":1} [in probe-ws]`,
	}
}

// look is the requests of a look that found the experiments given deleted
// under the name of a tombstone, and asked each what it holds.
func look(tombstones ...string) []string {
	requests := []string{lookForExperiments}
	for _, id := range tombstones {
		requests = append(requests, askedWhatItHolds(id)...)
	}
	return append(requests, lookForTheRest...)
}

func workspaceConfig(changes attributes) attributes {
	config := attributes{"name": probeWorkspace}
	maps.Copy(config, changes)
	return config
}

// workspaceProbe is the state of workspace-create.json: nothing but a name.
func workspaceProbe(changes attributes) attributes {
	state := attributes{"name": probeWorkspace, "description": nil, "default_artifact_root": nil, "delete_mode": "RESTRICT"}
	maps.Copy(state, changes)
	return state
}

// workspaceFull is the state of workspace-get.json.
func workspaceFull(changes attributes) attributes {
	return workspaceProbe(merged(attributes{
		"description": "Team A", "default_artifact_root": "s3://probe-bucket/team-a",
	}, changes))
}

func merged(base, changes attributes) attributes {
	out := maps.Clone(base)
	maps.Copy(out, changes)
	return out
}

func workspaceBare(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "workspace-create.json"))
}

func workspaceFound(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "workspace-get.json"))
}

func workspaceGone(t *testing.T) answer {
	t.Helper()
	return answer{
		status: http.StatusNotFound,
		body:   strings.ReplaceAll(recorded(t, "workspace-get-not-found.json"), "probe-none", probeWorkspace),
	}
}

var noContent = answer{status: http.StatusNoContent}

// notEmpty is the server's refusal to delete a workspace that holds
// something.
func notEmpty(t *testing.T) answer {
	t.Helper()
	return answer{status: http.StatusInternalServerError, body: recorded(t, "invalid-state.json")}
}

// experimentsListed is a page of the search for experiments, each given as
// "id name stage".
func experimentsListed(experiments ...string) answer {
	listed := make([]string, len(experiments))
	for i, experiment := range experiments {
		parts := strings.Fields(experiment)
		listed[i] = fmt.Sprintf(`{"experiment_id":%q,"name":%q,"lifecycle_stage":%q,"workspace":"probe-ws"}`,
			parts[0], parts[1], parts[2])
	}
	return ok(`{"experiments":[` + strings.Join(listed, ",") + `]}`)
}

// holding sets what a workspace of the scripted server holds: nothing,
// unless a route is given another answer afterwards.
func holding(t *testing.T, server *scripted, experiments ...string) *scripted {
	t.Helper()
	server.on(experimentsSearchRoute, experimentsListed(experiments...))
	for _, route := range []string{
		modelsSearchRoute, datasetsSearchRoute, webhookListRoute, secretListRoute, definitionListRoute,
		endpointListRoute, budgetListRoute, guardrailListRoute, mcpServerListRoute, skillListRoute,
		runsRoute, tracesRoute, modelsRoute,
	} {
		server.on(route, emptyObject(t))
	}
	return server
}

func TestWorkspaceValidate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		config    attributes
		wantError string // empty: valid
	}{
		{name: "a name alone", config: workspaceConfig(nil)},
		{name: "everything", config: workspaceConfig(attributes{
			"description": "Team A", "default_artifact_root": "s3://bucket/prefix", "delete_mode": "CASCADE",
		})},
		{name: "the shortest name", config: attributes{"name": "ab"}},
		{name: "digits alone", config: attributes{"name": "12"}},
		{name: "the longest name", config: attributes{"name": strings.Repeat("a", 63)}},
		// What the newest tested release takes; an older one is told by the plan.
		{name: "two hyphens in a row", config: attributes{"name": "a--b"}},
		// The default workspace is imported under its name.
		{name: "the default workspace", config: attributes{"name": "default"}},
		{name: "values that are not known yet", config: attributes{
			"name": unknown{}, "description": unknown{}, "default_artifact_root": unknown{}, "delete_mode": unknown{},
		}},
		{name: "one character", config: attributes{"name": "a"}, wantError: "Invalid workspace name"},
		{name: "64 characters", config: attributes{"name": strings.Repeat("a", 64)}, wantError: "must have 2 to 63 characters"},
		{name: "an upper-case letter", config: attributes{"name": "Team-a"}, wantError: "Invalid workspace name"},
		{name: "an underscore", config: attributes{"name": "team_a"}, wantError: "Invalid workspace name"},
		{name: "a hyphen in front", config: attributes{"name": "-team"}, wantError: "must start and end with a letter or a digit"},
		{name: "a hyphen at the end", config: attributes{"name": "team-"}, wantError: "Invalid workspace name"},
		{name: "a line break at the end", config: attributes{"name": "team\n"}, wantError: "Invalid workspace name"},
		{name: "a slash", config: attributes{"name": "team/a"}, wantError: "Invalid workspace name"},
		{name: "a name of the server", config: attributes{"name": "workspaces"}, wantError: "workspaces, api, ajax-api, static-files"},
		{name: "another name of the server", config: attributes{"name": "static-files"}, wantError: "Invalid workspace name"},
		{name: "an empty description", config: workspaceConfig(attributes{"description": ""}), wantError: "description"},
		{name: "an empty root", config: workspaceConfig(attributes{"default_artifact_root": ""}), wantError: "Invalid artifact root"},
		{
			name: "a root that is a relative path", config: workspaceConfig(attributes{"default_artifact_root": "relative/path"}),
			wantError: "must be a URI with a scheme, such as s3://bucket/prefix, or an absolute path",
		},
		{
			// A scheme of one letter is none to MLflow.
			name: "a root that looks like a drive", config: workspaceConfig(attributes{"default_artifact_root": "C:team-a"}),
			wantError: "Invalid artifact root",
		},
		{
			name: "white space around the root", config: workspaceConfig(attributes{"default_artifact_root": " s3://bucket/prefix"}),
			wantError: "without white space before or after it",
		},
		{
			// What every tested release refuses, for a URI and for a path.
			name: "a root with a fragment", config: workspaceConfig(attributes{"default_artifact_root": "s3://bucket/prefix#part"}),
			wantError: "without a fragment, which is a # with something after it",
		},
		{
			name: "a path with a fragment", config: workspaceConfig(attributes{"default_artifact_root": "/mnt/artifacts#part"}),
			wantError: "Invalid artifact root",
		},
		{
			name: "a fragment behind a query", config: workspaceConfig(attributes{"default_artifact_root": "s3://bucket/prefix?a=1#part"}),
			wantError: "Invalid artifact root",
		},
		// A # at the very end is no fragment to MLflow, which stores it.
		{name: "a root that ends with a #", config: workspaceConfig(attributes{"default_artifact_root": "s3://bucket/prefix#"})},
		// Left to the server: whether it refuses params depends on the scheme.
		{name: "a root with params", config: workspaceConfig(attributes{"default_artifact_root": "/mnt/artifacts;v=1"})},
		{name: "a root with a query", config: workspaceConfig(attributes{"default_artifact_root": "s3://bucket/prefix?a=1"})},
		{name: "an absolute path", config: workspaceConfig(attributes{"default_artifact_root": "/mnt/artifacts"})},
		{name: "a root of MLflow's own scheme", config: workspaceConfig(attributes{"default_artifact_root": "mlflow-artifacts:/team-a"})},
		{name: "a mode in lower case", config: workspaceConfig(attributes{"delete_mode": "cascade"}), wantError: "delete_mode"},
		{name: "a mode nobody has", config: workspaceConfig(attributes{"delete_mode": "FORCE"}), wantError: "delete_mode"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			diagnostics := newProtocol(t).validateResource(workspaceType, tc.config)
			if tc.wantError == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			if !hasError(diagnostics) {
				t.Fatalf("the configuration is valid, want an error with %q", tc.wantError)
			}
			wantDiagnostics(t, diagnostics, tc.wantError)
		})
	}
}

func TestWorkspacePlan(t *testing.T) {
	const adminNeeded = `Creating, changing and deleting workspaces: the provider's user must be an administrator; this ` +
		`server reports user "admin" without the admin flag`
	tests := []struct {
		name string
		// without makes the server one that runs without workspaces.
		without  bool
		nonAdmin bool
		version  string
		// noAuth makes the server one that runs without the basic-auth app.
		noAuth bool
		// down makes the server one that does not answer.
		down         bool
		state        attributes
		config       attributes
		want         attributes
		wantReplaces []string
		wantWarning  string
		wantErrors   []string
	}{
		{
			name: "created: RESTRICT unless the configuration says otherwise", config: workspaceConfig(nil),
			want: workspaceProbe(nil),
		},
		{name: "nothing changes: nothing is asked", nonAdmin: true, state: workspaceFull(nil), config: workspaceFull(nil), want: workspaceFull(nil)},
		{
			name: "a description goes and a root comes: an update", state: workspaceFull(attributes{"default_artifact_root": nil}),
			config: workspaceConfig(attributes{"default_artifact_root": "/mnt/artifacts"}),
			want:   workspaceProbe(attributes{"default_artifact_root": "/mnt/artifacts"}),
		},
		{
			name: "another name: a replacement", state: workspaceFull(nil), config: attributes{"name": "team-b"},
			want: workspaceProbe(attributes{"name": "team-b"}), wantReplaces: []string{`AttributeName("name")`},
		},
		{
			name: "another delete mode: an update", state: workspaceFull(nil), config: workspaceFull(attributes{"delete_mode": "CASCADE"}),
			want: workspaceFull(attributes{"delete_mode": "CASCADE"}),
		},
		{
			// The way out that a refused destroy names does not work in one
			// step with another name: the destroy reads the mode from the
			// state. The plan is where that can be said in time.
			name: "another name and another delete mode: the destroy uses the mode of the state", state: workspaceFull(nil),
			config: attributes{"name": "team-b", "delete_mode": "CASCADE"},
			want:   workspaceProbe(attributes{"name": "team-b", "delete_mode": "CASCADE"}), wantReplaces: []string{`AttributeName("name")`},
			wantWarning: `Another name replaces the workspace "probe-ws", and the destroy of that replacement reads delete_mode ` +
				`from the Terraform state, where it is RESTRICT. The mode of the configuration, CASCADE, is for the workspace ` +
				`"team-b" that is created.`,
		},
		{
			// Whoever thinks that RESTRICT protects the workspace of the state.
			name: "another name, and the mode goes: the destroy still deletes for good", state: workspaceFull(attributes{"delete_mode": "CASCADE"}),
			config: attributes{"name": "team-b"}, want: workspaceProbe(attributes{"name": "team-b"}),
			wantReplaces: []string{`AttributeName("name")`},
			wantWarning:  "from the Terraform state, where it is CASCADE. The mode of the configuration, RESTRICT, is for the workspace",
		},
		{
			name: "another name with the mode of the state: nothing to say", state: workspaceFull(attributes{"delete_mode": "CASCADE"}),
			config: attributes{"name": "team-b", "delete_mode": "CASCADE"},
			want:   workspaceProbe(attributes{"name": "team-b", "delete_mode": "CASCADE"}), wantReplaces: []string{`AttributeName("name")`},
		},
		{
			// A state that an import left before its first read has no mode,
			// and is destroyed as RESTRICT says.
			name: "another name for a state without a mode", state: attributes{"name": probeWorkspace},
			config: attributes{"name": "team-b"}, want: workspaceProbe(attributes{"name": "team-b"}),
			wantReplaces: []string{`AttributeName("name")`},
		},
		{
			// `mlflow server --enable-workspaces` alone: nobody is an
			// administrator there, and nobody has to be.
			name: "created on a server with workspaces and without the auth app", noAuth: true, config: workspaceConfig(nil),
			want: workspaceProbe(nil),
		},
		{
			name: "changed on a server with workspaces and without the auth app", noAuth: true, state: workspaceFull(nil),
			config: workspaceFull(attributes{"description": "changed"}), want: workspaceFull(attributes{"description": "changed"}),
		},
		{
			name: "created by a user who is not an administrator", nonAdmin: true, config: workspaceConfig(nil),
			wantErrors: []string{"The MLflow server does not support this", adminNeeded},
		},
		{
			name: "changed by a user who is not an administrator", nonAdmin: true, state: workspaceFull(nil),
			config: workspaceFull(attributes{"description": "changed"}), wantErrors: []string{adminNeeded},
		},
		{
			// A setting of the destroy, which such a user cannot run either.
			name: "another delete mode by a user who is not an administrator", nonAdmin: true, state: workspaceFull(nil),
			config: workspaceFull(attributes{"delete_mode": "CASCADE"}), wantErrors: []string{adminNeeded},
		},
		{
			name: "a server without workspaces", without: true, config: workspaceConfig(nil),
			wantErrors: []string{
				"The MLflow server does not support this",
				"Creating, changing and deleting workspaces: the server must run with workspaces; this server reports " +
					"workspaces_enabled = false",
			},
		},
		{
			name: "two hyphens in a row before the release that takes them", version: "3.15.2", config: attributes{"name": "team--a"},
			wantErrors: []string{
				"The server does not take this name", `The name "team--a" has two hyphens in a row.`,
				"Workspace names with two hyphens in a row: MLflow 3.16.0 or newer is needed; this server reports 3.15.2.",
			},
		},
		{
			name: "two hyphens in a row on the first release that takes them", version: "3.16.0", config: attributes{"name": "team--a"},
			want: workspaceProbe(attributes{"name": "team--a"}),
		},
		{
			// Left to the server, which answers for itself.
			name: "two hyphens in a row on a server that does not tell its release", version: "unknown",
			config: attributes{"name": "team--a"}, want: workspaceProbe(attributes{"name": "team--a"}),
		},
		{
			name: "a replacement by a name with two hyphens, before the release that takes them", version: "3.14.0",
			state: workspaceFull(nil), config: attributes{"name": "team--a"}, wantReplaces: []string{`AttributeName("name")`},
			wantErrors: []string{"two hyphens in a row"},
		},
		{
			name: "the default workspace, created", config: attributes{"name": "default"},
			wantErrors: []string{
				"The default workspace exists already", "terraform import mlflow_workspace.<name> default", "`tofu import`",
			},
		},
		{
			name: "a replacement by the default workspace", state: workspaceFull(nil), config: attributes{"name": "default"},
			wantReplaces: []string{`AttributeName("name")`}, wantErrors: []string{"The default workspace exists already"},
		},
		{
			// A replacement destroys the workspace of the state first.
			name: "the default workspace, replaced by another name", state: workspaceProbe(attributes{"name": "default"}),
			config: attributes{"name": "team-b"}, wantReplaces: []string{`AttributeName("name")`},
			wantErrors: []string{"The default workspace cannot be deleted", "Nothing was sent to the server."},
		},
		{
			name: "the default workspace, imported and changed: an update", state: workspaceProbe(attributes{"name": "default"}),
			config: attributes{"name": "default", "description": "Shared"},
			want:   workspaceProbe(attributes{"name": "default", "description": "Shared"}),
		},
		{
			name: "the default workspace, destroyed", state: workspaceProbe(attributes{"name": "default"}),
			wantErrors: []string{
				"The default workspace cannot be deleted", "Nothing was sent to the server.", "`terraform state rm <address>`",
				"`removed` block", "destroy = false",
			},
		},
		{name: "destroyed: nothing to say", nonAdmin: true, state: workspaceFull(nil)},
		{
			name: "created while the server does not answer: left to the apply", down: true, config: workspaceConfig(nil),
			want: workspaceProbe(nil), wantWarning: "The MLflow server does not answer yet",
		},
		{
			name: "changed while the server does not answer: an error", down: true, state: workspaceFull(nil),
			config: workspaceFull(attributes{"description": "changed"}), wantErrors: []string{"Cannot identify the MLflow server"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: !tc.without, auth: !tc.noAuth, nonAdmin: tc.nonAdmin, version: tc.version}
			mlflow := server.configured(nil)
			if tc.down {
				mlflow = newProtocol(t)
				if diagnostics := mlflow.configure(map[string]any{"tracking_uri": "http://127.0.0.1:1", "max_retries": int64(0)}); len(diagnostics) > 0 {
					t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
				}
			}
			plan, diagnostics := mlflow.plan(workspaceType, tc.state, tc.config)
			switch {
			case len(tc.wantErrors) > 0:
				if !hasError(diagnostics) {
					t.Fatalf("the plan succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			case tc.wantWarning != "":
				wantDiagnostics(t, diagnostics, tc.wantWarning)
			default:
				wantDiagnostics(t, diagnostics)
			}
			if tc.want != nil && plan.state.String() != tc.want.String() {
				t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, tc.want)
			}
			if !slices.Equal(plan.replaces, tc.wantReplaces) {
				t.Errorf("the plan replaces for %v, want %v", plan.replaces, tc.wantReplaces)
			}
			// A plan asks the server what it is and nothing about the
			// workspace: the read before it has done that.
			if got := server.requests(); len(got) > 0 {
				t.Errorf("the plan sent %q, want nothing", got)
			}
		})
	}
}

// A provider block that waits for values of the same apply has no client
// yet. The plan of a workspace then asks nobody, and still says what needs
// no server: that nothing creates the default workspace, and nothing
// deletes it.
func TestWorkspacePlanWhileTheProviderWaits(t *testing.T) {
	tests := []struct {
		name         string
		state        attributes
		config       attributes
		want         attributes
		wantReplaces []string
		wantError    string
	}{
		{name: "created", config: workspaceConfig(nil), want: workspaceProbe(nil)},
		{
			name: "changed", state: workspaceFull(nil), config: workspaceFull(attributes{"description": "changed"}),
			want: workspaceFull(attributes{"description": "changed"}),
		},
		{
			// Left to the apply, which knows the release of the server.
			name: "two hyphens in a row", config: attributes{"name": "team--a"}, want: workspaceProbe(attributes{"name": "team--a"}),
		},
		{name: "the default workspace, created", config: attributes{"name": "default"}, wantError: "The default workspace exists already"},
		{
			name: "the default workspace, replaced by another name", state: workspaceProbe(attributes{"name": "default"}),
			config: attributes{"name": "team-b"}, wantReplaces: []string{`AttributeName("name")`},
			wantError: "The default workspace cannot be deleted",
		},
		{
			name: "the default workspace, destroyed", state: workspaceProbe(attributes{"name": "default"}),
			wantError: "The default workspace cannot be deleted",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearEnvironment(t)
			mlflow := newProtocol(t)
			if diagnostics := mlflow.configure(map[string]any{"tracking_uri": unknown{}}); len(diagnostics) > 0 {
				t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
			}
			plan, diagnostics := mlflow.plan(workspaceType, tc.state, tc.config)
			if tc.wantError == "" {
				wantDiagnostics(t, diagnostics)
			} else {
				if !hasError(diagnostics) {
					t.Fatalf("the plan succeeded, want an error with %q", tc.wantError)
				}
				wantDiagnostics(t, diagnostics, tc.wantError)
			}
			if tc.want != nil && plan.state.String() != tc.want.String() {
				t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, tc.want)
			}
			if !slices.Equal(plan.replaces, tc.wantReplaces) {
				t.Errorf("the plan replaces for %v, want %v", plan.replaces, tc.wantReplaces)
			}
		})
	}
}

func TestWorkspaceCreate(t *testing.T) {
	const fullCreate = `POST 3.0:workspaces {"name":"probe-ws","description":"Team A","default_artifact_root":"s3://probe-bucket/team-a"}`
	taken := func(t *testing.T) answer {
		return refusedWith(t, http.StatusBadRequest, "workspace-already-exists.json")
	}
	tests := []struct {
		name         string
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "created: the state is what the server returns", config: workspaceConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceCreateRoute, answer{status: http.StatusCreated, body: recorded(t, "workspace-create.json")}).
					on(workspaceGetRoute, workspaceBare(t))
			},
			wantState: workspaceProbe(nil), wantRequests: []string{workspaceCreate, workspaceRead},
		},
		{
			// The trace archival configuration of the answer is no part of
			// the state, and the mode no part of the request.
			name: "with everything", config: workspaceFull(attributes{"delete_mode": "SET_DEFAULT"}),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceCreateRoute, workspaceFound(t)).on(workspaceGetRoute, workspaceFound(t))
			},
			wantState: workspaceFull(attributes{"delete_mode": "SET_DEFAULT"}), wantRequests: []string{fullCreate, workspaceRead},
		},
		{
			name: "every attribute of the state is the server's, and none the plan's", config: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceCreateRoute, workspaceFound(t)).on(workspaceGetRoute, ok(recorded(t, "workspace-get-cleared.json")))
			},
			wantState: workspaceProbe(nil), wantRequests: []string{fullCreate, workspaceRead},
		},
		{
			name: "created and not read back: in the state all the same, with what the create answered", config: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceCreateRoute, workspaceFound(t)).on(workspaceGetRoute, badGateway)
			},
			wantState: workspaceFull(nil), wantRequests: []string{fullCreate, workspaceRead},
			wantErrors: []string{"The workspace was created and could not be read", "It is in the Terraform state.", "tainted"},
		},
		{
			// Nothing of the server's sentence about the name is repeated:
			// it ends in the statement of its database.
			name: "the name is taken: the import command, and nothing taken over", config: workspaceConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceCreateRoute, taken(t)).on(workspaceGetRoute, workspaceFound(t))
			},
			wantRequests: []string{workspaceCreate, workspaceRead},
			wantErrors: []string{
				"The workspace already exists", `A workspace named "probe-ws" already exists on the server.`,
				"  terraform import mlflow_workspace.<name> probe-ws", "`tofu import`",
			},
		},
		{
			name: "the name is taken, and nothing has it a moment later", config: workspaceConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceCreateRoute, taken(t)).on(workspaceGetRoute, workspaceGone(t))
			},
			wantRequests: []string{workspaceCreate, workspaceRead},
			wantErrors:   []string{"Cannot create the workspace", "it may have been deleted in between. Apply again."},
			wantAbsent:   []string{"terraform import"},
		},
		{
			name: "the name is taken, and the read is refused", config: workspaceConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceCreateRoute, taken(t)).on(workspaceGetRoute, forbidden(t))
			},
			wantRequests: []string{workspaceCreate, workspaceRead},
			wantErrors:   []string{"Cannot create the workspace", "to say how to import it, and that failed", "Permission denied"},
		},
		{
			name: "the answer is lost, and the workspace is there: not taken over", config: workspaceConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceCreateRoute, badGateway).on(workspaceGetRoute, workspaceBare(t))
			},
			wantRequests: []string{workspaceCreate, workspaceRead},
			wantErrors: []string{
				"The creation of the workspace was not confirmed", "the server may have applied the request all the same",
				`The server has a workspace named "probe-ws" now.`, "takes over nothing on a guess",
				"  terraform import mlflow_workspace.<name> probe-ws",
			},
			wantAbsent: []string{"Apply again"},
		},
		{
			// MLflow's own 503: under the basic-auth app the roles of a new
			// workspace are a step after the workspace.
			name: "the answer is MLflow's 503, and the workspace is not there: apply again", config: workspaceConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceCreateRoute, refusedWith(t, http.StatusServiceUnavailable, "temporarily-unavailable.json")).
					on(workspaceGetRoute, workspaceGone(t))
			},
			wantRequests: []string{workspaceCreate, workspaceRead},
			wantErrors:   []string{"Cannot create the workspace", `The server has no workspace named "probe-ws"`, "Apply again."},
			wantAbsent:   []string{"terraform import"},
		},
		{
			name: "the answer is lost, and so is the read", config: workspaceConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceCreateRoute, badGateway).on(workspaceGetRoute, badGateway)
			},
			wantRequests: []string{workspaceCreate, workspaceRead},
			wantErrors: []string{
				"Cannot create the workspace", "to see whether the request was applied, and that failed too",
				"If the workspace exists, import it before the next apply",
			},
		},
		{
			name: "a success that is no workspace: an answer that was lost", config: workspaceConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceCreateRoute, ok("<html><title>Sign in</title></html>")).on(workspaceGetRoute, workspaceGone(t))
			},
			wantRequests: []string{workspaceCreate, workspaceRead},
			wantErrors:   []string{"Cannot create the workspace", "the request was not applied. Apply again."},
		},
		{
			// A sentence of the server that can be passed on.
			name: "a root the server does not take", config: workspaceConfig(attributes{"default_artifact_root": "/mnt/artifacts;v=1"}),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceCreateRoute, refusedWith(t, http.StatusBadRequest, "workspace-artifact-root-params.json"))
			},
			wantRequests: []string{`POST 3.0:workspaces {"name":"probe-ws","default_artifact_root":"/mnt/artifacts;v=1"}`},
			wantErrors:   []string{"Cannot create the workspace", "'default_artifact_root' URL can't include fragments or params."},
		},
		{
			name: "refused by the server", config: workspaceConfig(nil),
			script:       func(t *testing.T, server *scripted) { server.on(workspaceCreateRoute, forbidden(t)) },
			wantRequests: []string{workspaceCreate},
			wantErrors: []string{
				"Cannot create the workspace", "Permission denied",
				"lets only an administrator create, change or delete a workspace",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: true}
			tc.script(t, server)
			// The workspace of the provider is no part of a call about a
			// workspace: none of the requests below is "in" one.
			state, diagnostics := server.configured(map[string]any{"workspace": "team-a"}).apply(workspaceType, nil, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if got, want := state.String(), tc.wantState.String(); got != want {
				t.Errorf("state =\n  %s\nwant\n  %s", got, want)
			}
			if got := server.requests(); !slices.Equal(got, tc.wantRequests) {
				t.Errorf("requests =\n  %q\nwant\n  %q", got, tc.wantRequests)
			}
		})
	}
}

// What a plan could not know, an apply refuses before it sends anything.
func TestWorkspaceApplyRefusesWhatNoPlanKnew(t *testing.T) {
	tests := []struct {
		name    string
		version string
		// nonAdmin makes the provider's user one who is no administrator,
		// which a plan knows unless the provider block waited for values.
		nonAdmin  bool
		prior     attributes
		planned   attributes
		wantError string
	}{
		{name: "the default workspace", planned: workspaceProbe(attributes{"name": "default"}), wantError: "The default workspace exists already"},
		{
			// On the two older tested releases nothing but this check keeps
			// such a user from a change or a delete.
			name: "a create by a user who is not an administrator", nonAdmin: true, planned: workspaceProbe(nil),
			wantError: "Creating, changing and deleting workspaces: the provider's user must be an administrator",
		},
		{
			name: "an update by a user who is not an administrator", nonAdmin: true, prior: workspaceFull(nil),
			planned:   workspaceFull(attributes{"description": "changed"}),
			wantError: "Creating, changing and deleting workspaces: the provider's user must be an administrator",
		},
		{
			name: "a change of the delete mode alone by a user who is not an administrator", nonAdmin: true, prior: workspaceFull(nil),
			planned:   workspaceFull(attributes{"delete_mode": "CASCADE"}),
			wantError: "Creating, changing and deleting workspaces: the provider's user must be an administrator",
		},
		{
			name: "a root with a fragment", planned: workspaceProbe(attributes{"default_artifact_root": "s3://bucket/x#part"}),
			wantError: "without a fragment",
		},
		{
			name: "two hyphens before the release that takes them", version: "3.15.2",
			planned: workspaceProbe(attributes{"name": "team--a"}), wantError: "MLflow 3.16.0 or newer is needed",
		},
		{name: "an empty description", planned: workspaceProbe(attributes{"description": ""}), wantError: "The description is empty"},
		{
			name: "a root with white space", planned: workspaceProbe(attributes{"default_artifact_root": "s3://bucket/x "}),
			wantError: "Nothing was sent to the server.",
		},
		{
			name: "an update to an empty description", prior: workspaceFull(nil), planned: workspaceFull(attributes{"description": ""}),
			wantError: "The description is empty",
		},
		{
			name: "an update to a relative root", prior: workspaceFull(nil),
			planned: workspaceFull(attributes{"default_artifact_root": "relative"}), wantError: "Invalid artifact root",
		},
		{
			// Only the root that the state has is left as it is.
			name: "an update of a relative root to another one", prior: workspaceFull(attributes{"default_artifact_root": "relative"}),
			planned:   workspaceFull(attributes{"default_artifact_root": "another/relative"}),
			wantError: `default_artifact_root turned out to be "another/relative"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: true, auth: true, nonAdmin: tc.nonAdmin, version: tc.version}
			state, diagnostics := server.configured(nil).applyPlanned(workspaceType, tc.prior, tc.planned, tc.planned)
			if !hasError(diagnostics) {
				t.Fatalf("the apply succeeded, want an error with %q", tc.wantError)
			}
			wantDiagnostics(t, diagnostics, tc.wantError)
			// What was refused is not in the state: it stays the one before.
			if got, want := state.String(), tc.prior.String(); got != want {
				t.Errorf("state =\n  %s\nwant\n  %s", got, want)
			}
			if got := server.requests(); len(got) > 0 {
				t.Errorf("the apply sent %q, want nothing", got)
			}
		})
	}
}

func TestWorkspaceRead(t *testing.T) {
	tests := []struct {
		name         string
		nonAdmin     bool
		without      bool
		state        attributes
		answer       func(t *testing.T) answer
		wantState    attributes
		wantRequests []string
		wantErrors   []string
	}{
		{
			// The trace archival configuration, which the provider does not
			// manage, is in the answer and not in the state.
			name: "found", state: workspaceProbe(attributes{"delete_mode": "CASCADE"}), answer: workspaceFound,
			wantState: workspaceFull(attributes{"delete_mode": "CASCADE"}), wantRequests: []string{workspaceRead},
		},
		{
			// What an update that took the description away leaves behind.
			name: "an empty description is none", state: workspaceFull(nil),
			answer:    func(t *testing.T) answer { return ok(recorded(t, "workspace-get-cleared.json")) },
			wantState: workspaceProbe(nil), wantRequests: []string{workspaceRead},
		},
		{
			name: "the first read after an import", state: attributes{"name": probeWorkspace, "delete_mode": "RESTRICT"},
			answer: workspaceFound, wantState: workspaceFull(nil), wantRequests: []string{workspaceRead},
		},
		{
			// Reading is not kept for an administrator.
			name: "by a user who is not an administrator", nonAdmin: true, state: workspaceFull(nil), answer: workspaceFound,
			wantState: workspaceFull(nil), wantRequests: []string{workspaceRead},
		},
		{name: "gone: out of the state", state: workspaceFull(nil), answer: workspaceGone, wantRequests: []string{workspaceRead}},
		{
			// The answer for a workspace that this user has no role in and
			// for one that does not exist: never "gone".
			name: "refused: an error, and still in the state", nonAdmin: true, state: workspaceFull(nil), answer: forbidden,
			wantState: workspaceFull(nil), wantRequests: []string{workspaceRead},
			wantErrors: []string{
				"Cannot read the workspace", "Permission denied", "From MLflow 3.18.0 on it lets another user read a workspace that " +
					"the user has a role in, and from MLflow 3.16.0 up to that release it refuses the read to every other user.",
				"It answers in the same words for a workspace that does not exist.", "`terraform state rm <address>`",
			},
		},
		{
			name: "a page of a proxy: an error, and still in the state", state: workspaceFull(nil),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "missing-route.html") },
			wantState: workspaceFull(nil), wantRequests: []string{workspaceRead}, wantErrors: []string{"Cannot read the workspace"},
		},
		{
			name: "no answer: an error, and still in the state", state: workspaceFull(nil),
			answer:    func(*testing.T) answer { return badGateway },
			wantState: workspaceFull(nil), wantRequests: []string{workspaceRead}, wantErrors: []string{"Cannot read the workspace"},
		},
		{
			// The capability check says it before any call.
			name: "a server without workspaces", without: true, state: workspaceFull(nil), answer: workspaceFound,
			wantState: workspaceFull(nil),
			wantErrors: []string{
				"The MLflow server does not support this",
				"Workspaces: the server must run with workspaces; this server reports workspaces_enabled = false",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := (&scripted{t: t, workspaces: !tc.without, auth: true, nonAdmin: tc.nonAdmin}).on(workspaceGetRoute, tc.answer(t))
			state, diagnostics := server.configured(nil).refresh(workspaceType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			if got, want := state.String(), tc.wantState.String(); got != want {
				t.Errorf("state =\n  %s\nwant\n  %s", got, want)
			}
			if got := server.requests(); !slices.Equal(got, tc.wantRequests) {
				t.Errorf("requests =\n  %q\nwant\n  %q", got, tc.wantRequests)
			}
		})
	}
}

func TestWorkspaceUpdate(t *testing.T) {
	const patch = "PATCH 3.0:workspaces/" + probeWorkspace + " "
	// relative is the state of a workspace that a server stored with a
	// relative path for its root.
	relative := workspaceFull(attributes{"default_artifact_root": "relative/path"})
	tests := []struct {
		name         string
		state        attributes
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
	}{
		{
			// Only what changes is in the request, so that the trace
			// archival configuration, and the root, stay as they are.
			name: "another description", state: workspaceFull(nil), config: workspaceFull(attributes{"description": "Team B"}),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceUpdateRoute, workspaceFound(t)).on(workspaceGetRoute, workspaceFound(t))
			},
			wantState: workspaceFull(nil), wantRequests: []string{patch + `{"description":"Team B"}`, workspaceRead},
		},
		{
			name: "another root, and another mode with it", state: workspaceFull(nil),
			config: workspaceFull(attributes{"default_artifact_root": "/mnt/artifacts", "delete_mode": "CASCADE"}),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceUpdateRoute, workspaceFound(t)).on(workspaceGetRoute, workspaceFound(t))
			},
			wantState:    workspaceFull(attributes{"delete_mode": "CASCADE"}),
			wantRequests: []string{patch + `{"default_artifact_root":"/mnt/artifacts"}`, workspaceRead},
		},
		{
			// An empty text takes the root away and leaves an empty
			// description, which the state reads as none.
			name: "the description and the root go", state: workspaceFull(nil), config: workspaceConfig(nil),
			script: func(t *testing.T, server *scripted) {
				cleared := ok(recorded(t, "workspace-get-cleared.json"))
				server.on(workspaceUpdateRoute, cleared).on(workspaceGetRoute, cleared)
			},
			wantState:    workspaceProbe(nil),
			wantRequests: []string{patch + `{"description":"","default_artifact_root":""}`, workspaceRead},
		},
		{
			// What a release before MLflow 3.17.0 stored, in a workspace that
			// was imported: the configuration ignores the attribute, so the
			// plan has the root of the state. It is not sent, and so not
			// held to what a configuration may say.
			name: "another description for a workspace whose root is a relative path", state: relative,
			config: workspaceFull(attributes{"description": "Team B", "default_artifact_root": "relative/path"}),
			script: func(t *testing.T, server *scripted) {
				stored := ok(strings.Replace(recorded(t, "workspace-get.json"), "s3://probe-bucket/team-a", "relative/path", 1))
				server.on(workspaceUpdateRoute, stored).on(workspaceGetRoute, stored)
			},
			wantState: relative, wantRequests: []string{patch + `{"description":"Team B"}`, workspaceRead},
		},
		{
			name: "another delete mode alone for such a workspace: nothing is sent", state: relative,
			config:    workspaceFull(attributes{"default_artifact_root": "relative/path", "delete_mode": "CASCADE"}),
			script:    func(*testing.T, *scripted) {},
			wantState: workspaceFull(attributes{"default_artifact_root": "relative/path", "delete_mode": "CASCADE"}),
		},
		{
			// A setting of the destroy alone: nothing is sent, and the
			// state is the one before with the new mode.
			name: "another delete mode alone: nothing is sent", state: workspaceFull(nil),
			config: workspaceFull(attributes{"delete_mode": "SET_DEFAULT"}), script: func(*testing.T, *scripted) {},
			wantState: workspaceFull(attributes{"delete_mode": "SET_DEFAULT"}),
		},
		{
			name: "gone since the plan", state: workspaceFull(nil), config: workspaceFull(attributes{"description": "Team B"}),
			script:    func(t *testing.T, server *scripted) { server.on(workspaceUpdateRoute, workspaceGone(t)) },
			wantState: workspaceFull(nil), wantRequests: []string{patch + `{"description":"Team B"}`},
			wantErrors: []string{"Cannot change the workspace", "Plan again: it will be planned to be created."},
		},
		{
			name: "not confirmed", state: workspaceFull(nil), config: workspaceFull(attributes{"description": "Team B"}),
			script:    func(_ *testing.T, server *scripted) { server.on(workspaceUpdateRoute, badGateway) },
			wantState: workspaceFull(nil), wantRequests: []string{patch + `{"description":"Team B"}`},
			wantErrors: []string{"The change of the workspace was not confirmed", "The Terraform state was not changed. Apply again"},
		},
		{
			name: "changed and not read back: the state stays", state: workspaceFull(nil),
			config: workspaceFull(attributes{"description": "Team B"}),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceUpdateRoute, workspaceFound(t)).on(workspaceGetRoute, badGateway)
			},
			wantState: workspaceFull(nil), wantRequests: []string{patch + `{"description":"Team B"}`, workspaceRead},
			wantErrors: []string{"The workspace was changed and could not be read"},
		},
		{
			name: "refused by the server", state: workspaceFull(nil), config: workspaceFull(attributes{"description": "Team B"}),
			script:    func(t *testing.T, server *scripted) { server.on(workspaceUpdateRoute, forbidden(t)) },
			wantState: workspaceFull(nil), wantRequests: []string{patch + `{"description":"Team B"}`},
			wantErrors: []string{"Cannot change the workspace", "lets only an administrator create, change or delete a workspace"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: true}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(workspaceType, tc.state, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			if got, want := state.String(), tc.wantState.String(); got != want {
				t.Errorf("state =\n  %s\nwant\n  %s", got, want)
			}
			if got := server.requests(); !slices.Equal(got, tc.wantRequests) {
				t.Errorf("requests =\n  %q\nwant\n  %q", got, tc.wantRequests)
			}
		})
	}
}

func TestWorkspaceDelete(t *testing.T) {
	const tombstone, second = "2 probe-gone-deleted-2 deleted", "7 another-deleted-7 deleted"
	hasRun := func(t *testing.T) answer { return ok(recorded(t, "runs-search-one.json")) }
	modes := func(mode string) attributes { return workspaceFull(attributes{"delete_mode": mode}) }
	tests := []struct {
		name string
		// gatewayOff makes the server one that reports its AI Gateway as
		// switched off.
		gatewayOff bool
		nonAdmin   bool
		// noAuth makes the server one that runs without the basic-auth app.
		noAuth bool
		// retries lets the client send again what it holds for safe to
		// send twice, as it does unless the provider block says otherwise.
		retries bool
		state   attributes
		script  func(t *testing.T, server *scripted)
		// wantLeft says that the destroy failed and the state stays.
		wantLeft     bool
		wantRequests []string
		wantTexts    []string
		wantAbsent   []string
	}{
		{
			// The server's own check decides that a workspace is empty: it
			// counts every table, and nothing else is asked.
			name: "RESTRICT, and the workspace is empty", state: workspaceFull(nil),
			script:       func(_ *testing.T, server *scripted) { server.on(workspaceDeleteRoute, noContent) },
			wantRequests: []string{restrict},
		},
		{
			name: "gone already", state: workspaceFull(nil),
			script:       func(t *testing.T, server *scripted) { server.on(workspaceDeleteRoute, workspaceGone(t)) },
			wantRequests: []string{restrict},
		},
		{
			// A state that an import left before its first read.
			name: "no mode in the state: RESTRICT", state: attributes{"name": probeWorkspace},
			script:       func(_ *testing.T, server *scripted) { server.on(workspaceDeleteRoute, noContent) },
			wantRequests: []string{restrict},
		},
		{
			name: "the default workspace: refused before anything is sent", state: workspaceProbe(attributes{"name": "default"}),
			script: func(*testing.T, *scripted) {}, wantLeft: true,
			wantTexts: []string{"The default workspace cannot be deleted", "`terraform state rm <address>`"},
		},
		{
			name: "by a user who is not an administrator: refused before anything is sent", nonAdmin: true, state: workspaceFull(nil),
			script: func(*testing.T, *scripted) {}, wantLeft: true,
			wantTexts: []string{"Creating, changing and deleting workspaces: the provider's user must be an administrator"},
		},
		{
			// What the destroys of mlflow_experiment leave behind. Moved,
			// and not deleted for good: what somebody writes into the
			// workspace in between is then moved as well.
			name: "RESTRICT, and all the workspace holds are experiments that a destroy left: moved, and gone", state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, tombstone, second).on(workspaceDeleteRoute, notEmpty(t), noContent)
			},
			wantRequests: slices.Concat([]string{restrict}, look("2", "7"), []string{setDefault}),
			wantTexts: []string{
				"What destroys left in the workspace was moved to the default workspace",
				`The provider found nothing in the workspace "probe-ws" but 2 experiments that a destroy left deleted and ` +
					"that hold nothing (probe-gone-deleted-2, another-deleted-7), and what the server keeps of webhooks that " +
					"were deleted in it, which no list shows, if there is any.",
				"`mlflow gc` removes it", "with the delete mode SET_DEFAULT",
				// What the provider cannot see is not said to be absent.
				"The provider asked for experiments, registered models and prompts, evaluation datasets, webhooks, the " +
					"secrets, model definitions, endpoints, budget policies and guardrails of the AI Gateway, and MCP servers " +
					"and skills on a release that has them. Whatever else this server keeps in a workspace was moved as well.",
			},
		},
		{
			// What a destroy of mlflow_webhook leaves behind: a row that the
			// server keeps and counts, and that no list shows. The server
			// names its table, and the provider finds no webhook.
			name: "RESTRICT, and all the workspace holds is a webhook that was deleted: moved, and gone", state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server).on(workspaceDeleteRoute,
					refusedWith(t, http.StatusInternalServerError, "workspace-not-empty-deleted-webhook.json"), noContent)
			},
			wantRequests: slices.Concat([]string{restrict}, look(), []string{setDefault}),
			wantTexts: []string{
				"What destroys left in the workspace was moved to the default workspace",
				`The provider found nothing in the workspace "probe-ws" but what the server keeps of webhooks that were ` +
					"deleted in it, which no list shows. MLflow keeps a deleted experiment",
			},
		},
		{
			// A webhook that is in use is no leftover.
			name: "RESTRICT, the server names the webhooks, and the provider finds one: refused", state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server).on(workspaceDeleteRoute,
					refusedWith(t, http.StatusInternalServerError, "workspace-not-empty-deleted-webhook.json")).
					on(webhookListRoute, ok(recorded(t, "webhook-list-last.json")))
			},
			wantLeft:     true,
			wantRequests: slices.Concat([]string{restrict}, look()),
			wantTexts:    []string{"The workspace is not empty", "holds 1 webhook (probe-renamed), and delete_mode is RESTRICT."},
		},
		{
			name: "RESTRICT, and the workspace holds what a user would miss: refused, with what is there", state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server).on(workspaceDeleteRoute, notEmpty(t)).
					on(experimentsSearchRoute, ok(recorded(t, "experiments-search.json")), ok(recorded(t, "experiments-search-last.json"))).
					on(modelsSearchRoute, ok(recorded(t, "registered-models-search-last.json")), ok(recorded(t, "registered-models-search-prompts.json"))).
					on(datasetsSearchRoute, ok(recorded(t, "datasets-search.json"))).
					on(webhookListRoute, ok(recorded(t, "webhook-list-last.json"))).
					on(secretListRoute, secretsListed("a", "b", "c", "d", "e")).
					on(budgetListRoute, ok(recorded(t, "gateway-budget-policy-list-last.json")))
			},
			wantLeft: true,
			wantRequests: slices.Concat([]string{
				restrict, lookForExperiments,
				`POST experiments/search {"max_results":1000,"page_token":"eyJvZmZzZXQiOiAyfQ==","view_type":"ALL"} [in probe-ws]`,
			}, askedWhatItHolds("2"), lookForTheRest),
			wantTexts: []string{
				"The workspace is not empty", `The workspace "probe-ws" holds 1 experiment (probe-active); `,
				"1 experiment that was deleted on the server (probe-third); 1 registered model (probe-second); 1 prompt (probe-prompt); ",
				"1 evaluation dataset (probe-dataset); 1 webhook (probe-renamed); 5 gateway secrets (a, b, c and 2 more); ",
				"1 budget policy (bp-",
				"1 experiment that a destroy left deleted and that holds nothing (probe-gone-deleted-2), and delete_mode is RESTRICT.",
				"Nothing was changed.", `"SET_DEFAULT" moves everything to the workspace "default"`,
				`"CASCADE" deletes everything for good`,
				// The way on is not one step when the destroy is the first
				// half of a replacement.
				"A destroy reads delete_mode from the Terraform state, so the mode has to be applied before the destroy, " +
					"while name is still the name of this workspace.",
				"If this destroy is the first half of a replacement, because name changed, put the name from before back " +
					"into the configuration, set delete_mode, apply, and change the name after that.",
			},
		},
		{
			// With force_destroy an experiment is destroyed with its runs,
			// which are then what the workspace holds.
			name: "RESTRICT, and an experiment that a destroy left holds a run: refused", state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, tombstone).on(workspaceDeleteRoute, notEmpty(t)).on(runsRoute, hasRun(t))
			},
			wantLeft:     true,
			wantRequests: slices.Concat([]string{restrict, lookForExperiments, askedWhatItHolds("2")[0]}, lookForTheRest),
			wantTexts: []string{
				"The workspace is not empty",
				"holds 1 deleted experiment that holds data (probe-gone-deleted-2, with at least one run), and delete_mode is RESTRICT.",
			},
		},
		{
			// Something the provider does not ask for: the server counts
			// it, and its sentence, which names a table, is passed on.
			name: "RESTRICT, and the provider finds nothing: the sentence of the server", state: workspaceFull(nil),
			script:       func(t *testing.T, server *scripted) { holding(t, server).on(workspaceDeleteRoute, notEmpty(t)) },
			wantLeft:     true,
			wantRequests: slices.Concat([]string{restrict}, look()),
			wantTexts: []string{
				"Cannot delete the workspace", "The provider found nothing in it among what it asks for, which is experiments, " +
					"registered models and prompts, evaluation datasets, webhooks",
				"The server said: ", "table 'experiments' still contains 1 resource(s)", "set delete_mode on this resource",
			},
		},
		{
			name: "RESTRICT, and the look fails", state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server).on(workspaceDeleteRoute, notEmpty(t)).on(webhookListRoute, forbidden(t))
			},
			wantLeft:     true,
			wantRequests: slices.Concat([]string{restrict}, look()[:5]),
			wantTexts: []string{
				"Cannot delete the workspace", "asked the server what the workspace holds, and that failed: list the webhooks:",
				"Permission denied",
			},
		},
		{
			// The objects of a gateway that is switched off cannot be asked
			// for, so nothing says that the experiments are all there is.
			name: "RESTRICT, experiments that a destroy left, and a gateway that is switched off: not moved", gatewayOff: true,
			state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, tombstone).on(workspaceDeleteRoute, notEmpty(t))
			},
			wantLeft:     true,
			wantRequests: slices.Concat([]string{restrict}, look("2")[:8], look()[len(look())-2:]),
			wantTexts: []string{
				"The workspace is not empty", "It could not ask for the objects of the AI Gateway, which is switched off " +
					"(the setting MLFLOW_ENABLE_AI_GATEWAY of the server)",
			},
		},
		{
			// What the tested releases keep in a workspace besides what the
			// provider manages. Beside what destroys left, a move would take
			// it to the default workspace without a word.
			name:  "RESTRICT, and a guardrail, an MCP server and skills beside an experiment that a destroy left: refused",
			state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, tombstone).on(workspaceDeleteRoute, notEmpty(t)).
					on(guardrailListRoute, ok(recorded(t, "gateway-guardrails-list-last.json"))).
					on(mcpServerListRoute, ok(recorded(t, "mcp-servers-list-last.json"))).
					on(skillListRoute, ok(recorded(t, "skills-list.json")), ok(recorded(t, "skills-list-last.json")))
			},
			wantLeft: true,
			wantRequests: slices.Concat([]string{restrict}, look("2"), []string{
				"3.0:skills?max_results=1000&page_token=eyJmaWx0ZXJfc3RyaW5nIjogbnVsbCwgIm9mZnNldCI6IDEsICJvcmRlcl9ieSI6IG51bG" +
					"wsICJxdWVyeV9zY29wZSI6ICJ3b3Jrc3BhY2U6cHJvYmUtd3M6c2tpbGxzIn0%3D [in probe-ws]",
			}),
			wantTexts: []string{
				"The workspace is not empty",
				`The workspace "probe-ws" holds 1 guardrail (probe-guard); 1 MCP server (com.example/probe-two); 2 skills ` +
					"(probe-one, @probe-org/probe-two); 1 experiment that a destroy left deleted and that holds nothing " +
					"(probe-gone-deleted-2), and delete_mode is RESTRICT.",
			},
		},
		{
			// A server that does not have a route has none of the objects.
			name:  "RESTRICT, experiments that a destroy left, and no route for MCP servers or skills: moved",
			state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				missing := answer{status: http.StatusNotFound, body: recorded(t, "missing-route.html")}
				holding(t, server, tombstone).on(workspaceDeleteRoute, notEmpty(t), noContent).
					on(mcpServerListRoute, missing).on(skillListRoute, missing)
			},
			wantRequests: slices.Concat([]string{restrict}, look("2"), []string{setDefault}),
			wantTexts:    []string{"What destroys left in the workspace was moved to the default workspace"},
		},
		{
			name:  "RESTRICT, and the list of the MCP servers fails",
			state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, tombstone).on(workspaceDeleteRoute, notEmpty(t)).on(mcpServerListRoute, forbidden(t))
			},
			wantLeft:     true,
			wantRequests: slices.Concat([]string{restrict}, look("2")[:len(look("2"))-1]),
			wantTexts:    []string{"asked the server what the workspace holds, and that failed: list the MCP servers:"},
		},
		{
			// The server compares the names of deleted webhooks too, and
			// keeps them for good: the second workspace with a webhook of
			// one name is not moved. Deleting for good is not what RESTRICT
			// says, so the provider leaves that to the configuration.
			name: "RESTRICT, and the move of what destroys left is refused: the mode that deletes it is named", state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, tombstone).on(workspaceDeleteRoute, notEmpty(t),
					refusedWith(t, http.StatusInternalServerError, "workspace-set-default-conflict-deleted-webhook.json"))
			},
			wantLeft:     true,
			wantRequests: slices.Concat([]string{restrict}, look("2"), []string{setDefault}),
			wantTexts: []string{
				"Cannot delete the workspace",
				`The provider found nothing in the workspace "probe-ws" but 1 experiment that a destroy left deleted`,
				// The server names the webhook, which nothing else can.
				"The server refused: ", "webhooks: 'probe-gone'",
				"it compares the names of deleted webhooks too", "Nothing was changed.",
				`set delete_mode = "CASCADE" on this resource, apply, and destroy again`,
				"If this destroy is the first half of a replacement",
			},
		},
		{
			name: "CASCADE: asked before the delete, and said afterwards", state: modes("CASCADE"),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, "1 probe-active active", tombstone).on(workspaceDeleteRoute, noContent).
					on(secretListRoute, secretsListed("probe-secret"))
			},
			wantRequests: slices.Concat(look("2"), []string{cascade}),
			wantTexts: []string{
				"What the workspace held was deleted",
				`The workspace "probe-ws" held 1 experiment (probe-active); 1 gateway secret (probe-secret); 1 experiment that a ` +
					"destroy left deleted and that holds nothing (probe-gone-deleted-2).",
				"It was deleted with the delete mode CASCADE, and what it held was deleted with it, for good.",
				"The roles of the workspace are gone with it.",
			},
		},
		{
			name: "CASCADE of an empty workspace: nothing to say", state: modes("CASCADE"),
			script:       func(t *testing.T, server *scripted) { holding(t, server).on(workspaceDeleteRoute, noContent) },
			wantRequests: slices.Concat(look(), []string{cascade}),
		},
		{
			// The configuration asked for the delete; that nobody knows
			// what went is said.
			name: "CASCADE, and the look fails: deleted, with a warning", state: modes("CASCADE"),
			script: func(t *testing.T, server *scripted) {
				holding(t, server).on(workspaceDeleteRoute, noContent).on(experimentsSearchRoute, badGateway)
			},
			wantRequests: []string{lookForExperiments, cascade},
			wantTexts: []string{
				"What the workspace held was deleted", "What that was is not known, because the provider could not ask before the delete",
			},
		},
		{
			name: "SET_DEFAULT: asked before the delete, and said afterwards", state: modes("SET_DEFAULT"),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, "1 probe-active active").on(workspaceDeleteRoute, noContent)
			},
			wantRequests: slices.Concat(look(), []string{setDefault}),
			wantTexts: []string{
				"What the workspace held was moved to the default workspace", "held 1 experiment (probe-active).",
				`what it held was moved to the workspace "default"`,
			},
		},
		{
			// Said by the two older tested releases in the words of the
			// database, and by the provider in its own: it has what both
			// workspaces hold.
			name: "SET_DEFAULT, and names are taken in the default workspace: named, in the provider's words", state: modes("SET_DEFAULT"),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, "1 probe-active active").
					on(workspaceDeleteRoute, refusedWith(t, http.StatusInternalServerError, "workspace-set-default-conflict-3.15.2.json")).
					on(secretListRoute, secretsListed("probe-secret", "only-here"), secretsListed("elsewhere", "probe-secret")).
					on(webhookListRoute, ok(recorded(t, "webhook-list-last.json")))
			},
			wantLeft:     true,
			wantRequests: slices.Concat(look(), []string{setDefault}, inDefault(look())),
			wantTexts: []string{
				"Cannot delete the workspace",
				`The MLflow server refuses to move what the workspace "probe-ws" holds to the workspace "default"`,
				"Nothing was changed.",
				`Both workspaces have: experiments: "probe-active"; webhooks: "probe-renamed"; gateway secrets: "probe-secret".`,
				`delete_mode = "CASCADE"`, "If this destroy is the first half of a replacement",
			},
			wantAbsent: []string{"only-here", "elsewhere"},
		},
		{
			name: "SET_DEFAULT is refused, and no name is taken among what the provider asks for", state: modes("SET_DEFAULT"),
			script: func(t *testing.T, server *scripted) {
				holding(t, server).on(workspaceDeleteRoute,
					refusedWith(t, http.StatusInternalServerError, "workspace-set-default-conflict.json"))
			},
			wantLeft:     true,
			wantRequests: slices.Concat(look(), []string{setDefault}, inDefault(look())),
			wantTexts: []string{
				"The provider found no name that both workspaces have among what it asks for", "The server said: ",
				"the following resources already exist in the default workspace",
				"A webhook that the server names and no list shows is one that was deleted", `delete_mode = "CASCADE"`,
			},
		},
		{
			// Somebody deleted the workspace before the destroy. The look
			// fails for a workspace that the server does not have, and
			// nothing is said to have been deleted with it.
			name: "CASCADE, and the workspace is gone already: nothing to say", state: modes("CASCADE"),
			script: func(t *testing.T, server *scripted) {
				server.on(experimentsSearchRoute, answer{
					status: http.StatusNotFound,
					body:   strings.ReplaceAll(recorded(t, "workspace-not-found.json"), "team-a", probeWorkspace),
				}).on(workspaceDeleteRoute, workspaceGone(t))
			},
			wantRequests: []string{lookForExperiments, cascade},
		},
		{
			// MLflow's own 503 can follow a delete that was applied. Sent a
			// second time, the delete would be answered as for a workspace
			// that never was there, and nothing would be said of what the
			// first one took.
			name: "CASCADE, and MLflow's 503 after the delete was applied: asked, and said all the same", retries: true,
			state: modes("CASCADE"),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, "1 probe-active active").
					on(workspaceDeleteRoute, refusedWith(t, http.StatusServiceUnavailable, "temporarily-unavailable.json"), workspaceGone(t)).
					on(workspaceGetRoute, workspaceGone(t))
			},
			wantRequests: slices.Concat(look(), []string{cascade, workspaceRead}),
			wantTexts: []string{
				"What the workspace held was deleted", "held 1 experiment (probe-active).",
				"what it held was deleted with it, for good",
			},
		},
		{
			name: "RESTRICT, and MLflow's 503 after the move of what destroys left was applied: said all the same", retries: true,
			state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, tombstone).
					on(workspaceDeleteRoute, notEmpty(t),
						refusedWith(t, http.StatusServiceUnavailable, "temporarily-unavailable.json"), workspaceGone(t)).
					on(workspaceGetRoute, workspaceGone(t))
			},
			wantRequests: slices.Concat([]string{restrict}, look("2"), []string{setDefault, workspaceRead}),
			wantTexts:    []string{"What destroys left in the workspace was moved to the default workspace"},
		},
		{
			name: "MLflow's 503, and the workspace is still there", retries: true, state: modes("SET_DEFAULT"),
			script: func(t *testing.T, server *scripted) {
				holding(t, server).
					on(workspaceDeleteRoute, refusedWith(t, http.StatusServiceUnavailable, "temporarily-unavailable.json")).
					on(workspaceGetRoute, workspaceFound(t))
			},
			wantLeft:     true,
			wantRequests: slices.Concat(look(), []string{setDefault, workspaceRead}),
			wantTexts:    []string{"Cannot delete the workspace", "The workspace is still there."},
		},
		{
			// `mlflow server --enable-workspaces` alone, which no lane of the
			// acceptance tests has: nobody is an administrator there.
			name: "RESTRICT on a server without the auth app: what destroys left is moved", noAuth: true, state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, tombstone).on(workspaceDeleteRoute, notEmpty(t), noContent)
			},
			wantRequests: slices.Concat([]string{restrict}, look("2"), []string{setDefault}),
			wantTexts:    []string{"What destroys left in the workspace was moved to the default workspace"},
		},
		{
			// Beside what a destroy left, a move would take them to the
			// default workspace without a word.
			name:  "RESTRICT, and model definitions and endpoints beside an experiment that a destroy left: refused",
			state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, tombstone).on(workspaceDeleteRoute, notEmpty(t)).
					on(definitionListRoute, ok(recorded(t, "gateway-model-definition-list.json"))).
					on(endpointListRoute, ok(recorded(t, "gateway-endpoint-list.json")))
			},
			wantLeft:     true,
			wantRequests: slices.Concat([]string{restrict}, look("2")),
			wantTexts: []string{
				"The workspace is not empty",
				`The workspace "probe-ws" holds 2 model definitions (probe-model-renamed, probe-second); 2 endpoints ` +
					"(probe-endpoint, probe-minimal); 1 experiment that a destroy left deleted and that holds nothing " +
					"(probe-gone-deleted-2), and delete_mode is RESTRICT.",
			},
		},
		{
			name:  "RESTRICT, and a model definition alone beside an experiment that a destroy left: refused",
			state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, tombstone).on(workspaceDeleteRoute, notEmpty(t)).
					on(definitionListRoute, ok(recorded(t, "gateway-model-definition-list.json")))
			},
			wantLeft:     true,
			wantRequests: slices.Concat([]string{restrict}, look("2")),
			wantTexts:    []string{"holds 2 model definitions (probe-model-renamed, probe-second); 1 experiment that a destroy left"},
		},
		{
			name:  "RESTRICT, and endpoints alone beside an experiment that a destroy left: refused",
			state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, tombstone).on(workspaceDeleteRoute, notEmpty(t)).
					on(endpointListRoute, ok(recorded(t, "gateway-endpoint-list.json")))
			},
			wantLeft:     true,
			wantRequests: slices.Concat([]string{restrict}, look("2")),
			wantTexts:    []string{"holds 2 endpoints (probe-endpoint, probe-minimal); 1 experiment that a destroy left"},
		},
		{
			// A server that does not report the switch of its gateway, as
			// the two older tested releases, says that it is off with the
			// answer to the first list. Its objects are then what nobody
			// could ask for, and nothing is taken for left-overs.
			name:  "RESTRICT, experiments that a destroy left, and a gateway that answers as one that is switched off: not moved",
			state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				holding(t, server, tombstone).on(workspaceDeleteRoute, notEmpty(t)).
					on(secretListRoute, refusedWith(t, http.StatusNotImplemented, "gateway-disabled.json"))
			},
			wantLeft:     true,
			wantRequests: slices.Concat([]string{restrict}, look("2")[:9], look()[len(look())-2:]),
			wantTexts: []string{
				"The workspace is not empty", "It could not ask for the objects of the AI Gateway, which is switched off " +
					"(the setting MLFLOW_ENABLE_AI_GATEWAY of the server)",
			},
		},
		{
			name: "the answer to the delete is lost, and the workspace is gone", state: modes("CASCADE"),
			script: func(t *testing.T, server *scripted) {
				holding(t, server).on(workspaceDeleteRoute, badGateway).on(workspaceGetRoute, workspaceGone(t))
			},
			wantRequests: slices.Concat(look(), []string{cascade, workspaceRead}),
		},
		{
			name: "the answer to the delete is lost, and the workspace is still there", state: workspaceFull(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(workspaceDeleteRoute, badGateway).on(workspaceGetRoute, workspaceFound(t))
			},
			wantLeft: true, wantRequests: []string{restrict, workspaceRead},
			wantTexts: []string{"Cannot delete the workspace", "The workspace is still there."},
		},
		{
			name: "the answer to the delete is lost, and so is the read", state: workspaceFull(nil),
			script: func(_ *testing.T, server *scripted) {
				server.on(workspaceDeleteRoute, badGateway).on(workspaceGetRoute, badGateway)
			},
			wantLeft: true, wantRequests: []string{restrict, workspaceRead},
			wantTexts: []string{"Whether the workspace is deleted is not known, because reading it failed too"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: true, auth: !tc.noAuth, nonAdmin: tc.nonAdmin, gatewayOff: tc.gatewayOff}
			tc.script(t, server)
			var settings map[string]any
			if tc.retries {
				settings = map[string]any{"max_retries": int64(1)}
			}
			left, diagnostics := server.configured(settings).destroy(workspaceType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantTexts...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if tc.wantLeft != hasError(diagnostics) || tc.wantLeft != (left != nil) {
				t.Errorf("the destroy failed: %t, and left a state: %t; want both %t\n%s",
					hasError(diagnostics), left != nil, tc.wantLeft, texts(diagnostics))
			}
			if !tc.wantLeft && len(tc.wantTexts) > 0 && !onlyWarnings(diagnostics) {
				t.Errorf("a destroy that went through says something that is no warning:\n%s", texts(diagnostics))
			}
			if got := server.requests(); !slices.Equal(got, tc.wantRequests) {
				t.Errorf("requests =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(tc.wantRequests, "\n  "))
			}
		})
	}
}

// inDefault is the requests of a look into the default workspace, made
// from those of a look into the workspace of the recorded answers.
func inDefault(requests []string) []string {
	moved := make([]string, len(requests))
	for i, request := range requests {
		moved[i] = strings.Replace(request, "[in probe-ws]", "[in default]", 1)
	}
	return moved
}

func onlyWarnings(diagnostics []*tfprotov6.Diagnostic) bool {
	return !slices.ContainsFunc(diagnostics, func(diagnostic *tfprotov6.Diagnostic) bool {
		return diagnostic.Severity != tfprotov6.DiagnosticSeverityWarning
	})
}

// A workspace is in no workspace: its import ID is its name, and nothing
// in front of a slash.
func TestWorkspaceImport(t *testing.T) {
	tests := []struct {
		name      string
		id        string
		wantError string // empty: imported under the id
	}{
		{name: "a name", id: "team-a"},
		{name: "the default workspace", id: "default"},
		{name: "two hyphens in a row", id: "team--a"},
		{name: "a workspace in front", id: "team-a/team-b", wantError: "without a workspace and a slash in front"},
		{name: "an upper-case letter", id: "Team-a", wantError: `got "Team-a"`},
		{name: "a name of the server", id: "api", wantError: "Invalid import ID"},
		{name: "nothing", id: "", wantError: "Invalid import ID"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: true}
			state, diagnostics := server.configured(nil).importing(workspaceType, tc.id)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, tc.wantError)
				if state != nil {
					t.Errorf("the import returns the state %s, want none", state)
				}
				return
			}
			wantDiagnostics(t, diagnostics)
			// The mode is the default, so that a configuration without it
			// plans nothing after the import.
			want := attributes{"name": tc.id, "description": nil, "default_artifact_root": nil, "delete_mode": "RESTRICT"}
			if state.String() != want.String() {
				t.Errorf("the import returns\n  %s\nwant\n  %s", state, want)
			}
			if got := server.requests(); len(got) > 0 {
				t.Errorf("the import sent %q, want nothing: the read that follows asks the server", got)
			}
		})
	}
}

// What a workspace holds, as a sentence lists it.
func TestWorkspaceContent(t *testing.T) {
	t.Parallel()
	var content workspaceContent
	const experiments = "experiments"
	if !content.empty() || content.leftOvers(experiments) || content.String() != "" {
		t.Errorf("an empty content: empty %t, left-overs alone %t, %q", content.empty(), content.leftOvers(experiments), content)
	}
	// Nothing that a list shows, and the server counts a webhook: one that
	// was deleted.
	if !content.leftOvers("webhooks") {
		t.Error("a workspace of which the server counts a webhook and the provider finds none is not taken for left-overs")
	}
	if got := content.leftOversText(); got != deletedWebhooks {
		t.Errorf("leftOversText() = %q, want %q", got, deletedWebhooks)
	}
	content.tombstones = []string{"a-deleted-1"}
	if content.empty() || !content.leftOvers(experiments) {
		t.Errorf("experiments that a destroy left: empty %t, left-overs alone %t", content.empty(), content.leftOvers(experiments))
	}
	content.unlisted = []string{"something"}
	if content.leftOvers(experiments) {
		t.Error("the content counts as left-overs alone although the provider could not ask for everything")
	}
	content.unlisted = nil
	content.add("webhook", "webhooks", nil)
	if !content.leftOvers(experiments) {
		t.Error("a kind without an object counts as something the workspace holds")
	}
	content.add("webhook", "webhooks", []string{"w1", "w2", "w3", "w4"})
	if content.leftOvers(experiments) || content.leftOvers("webhooks") {
		t.Error("a workspace with webhooks counts as one with nothing but left-overs")
	}
	want := "4 webhooks (w1, w2, w3 and 1 more); 1 experiment that a destroy left deleted and that holds nothing (a-deleted-1)"
	if got := content.String(); got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}

	here := workspaceContent{taken: map[string][]string{
		tableExperiments: {"e1", "e2"}, tableSecrets: {"s1"}, tableWebhooks: {"w1", "w1"},
	}}
	there := workspaceContent{taken: map[string][]string{
		tableExperiments: {"e2", "e3"}, tableSecrets: {"s2"}, tableWebhooks: {"w1"}, tableEndpoints: {"s1"},
	}}
	if got, want := here.takenIn(there), `experiments: "e2"; webhooks: "w1"`; got != want {
		t.Errorf("takenIn() = %q, want %q", got, want)
	}
	if got := here.takenIn(workspaceContent{}); got != "" {
		t.Errorf("takenIn() of an empty workspace = %q, want nothing", got)
	}
}

// A list of the look that fails leaves open what the workspace holds, and
// nothing is moved on a guess: each of the questions of a look, answered
// with a refusal beside an experiment that a destroy left.
func TestWorkspaceDeleteStopsAtAQuestionThatFails(t *testing.T) {
	const tombstone = "2 probe-gone-deleted-2 deleted"
	const whatItHolds = "ask what the deleted experiment 2 holds:"
	tests := []struct {
		name  string
		route string
		// before are the answers of the route to the requests that come
		// before the one that fails.
		before   []answer
		wantWhat string
		// wantAsked is how many requests of the look were sent, the one
		// that failed included.
		wantAsked int
	}{
		{name: "the experiments", route: experimentsSearchRoute, wantWhat: "list the experiments:", wantAsked: 1},
		{name: "the runs of a deleted experiment", route: runsRoute, wantWhat: whatItHolds, wantAsked: 2},
		{name: "the traces of a deleted experiment", route: tracesRoute, wantWhat: whatItHolds, wantAsked: 3},
		{name: "the logged models of a deleted experiment", route: modelsRoute, wantWhat: whatItHolds, wantAsked: 4},
		{name: "the registered models", route: modelsSearchRoute, wantWhat: "list the registered models and prompts:", wantAsked: 5},
		{
			name: "the prompts", route: modelsSearchRoute, before: []answer{emptyObject(t)},
			wantWhat: "list the registered models and prompts:", wantAsked: 6,
		},
		{name: "the evaluation datasets", route: datasetsSearchRoute, wantWhat: "list the evaluation datasets:", wantAsked: 7},
		{name: "the webhooks", route: webhookListRoute, wantWhat: "list the webhooks:", wantAsked: 8},
		{name: "the gateway secrets", route: secretListRoute, wantWhat: "list the gateway secrets:", wantAsked: 9},
		{name: "the model definitions", route: definitionListRoute, wantWhat: "list the model definitions:", wantAsked: 10},
		{name: "the endpoints", route: endpointListRoute, wantWhat: "list the endpoints:", wantAsked: 11},
		{name: "the budget policies", route: budgetListRoute, wantWhat: "list the budget policies:", wantAsked: 12},
		{name: "the guardrails", route: guardrailListRoute, wantWhat: "list the guardrails:", wantAsked: 13},
		{name: "the MCP servers", route: mcpServerListRoute, wantWhat: "list the MCP servers:", wantAsked: 14},
		{name: "the skills", route: skillListRoute, wantWhat: "list the skills:", wantAsked: 15},
	}
	whole := look("2")
	if last := tests[len(tests)-1].wantAsked; last != len(whole) {
		t.Fatalf("the look has %d requests and the cases end with the one numbered %d: a question of the look has no case", len(whole), last)
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: true, auth: true}
			holding(t, server, tombstone).on(workspaceDeleteRoute, notEmpty(t), noContent).
				on(tc.route, append(slices.Clone(tc.before), forbidden(t))...)
			left, diagnostics := server.configured(nil).destroy(workspaceType, workspaceFull(nil))
			wantDiagnostics(t, diagnostics, "Cannot delete the workspace",
				"asked the server what the workspace holds, and that failed: "+tc.wantWhat, "Permission denied", "Nothing was changed.")
			if !hasError(diagnostics) || left == nil {
				t.Errorf("the destroy failed: %t, and left a state: %t; want both\n%s", hasError(diagnostics), left != nil, texts(diagnostics))
			}
			// The server's own refusal, the look as far as it got, and no
			// second delete.
			want := slices.Concat([]string{restrict}, whole[:tc.wantAsked])
			if got := server.requests(); !slices.Equal(got, want) {
				t.Errorf("requests =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
			}
		})
	}
}

// The page of the resource dates the release from which a server refuses a
// relative path for the artifact root of a workspace, in a sentence that is
// written by hand. It has to be the release the tests go by.
func TestWorkspacePageDatesTheRelativeRoot(t *testing.T) {
	template, err := os.ReadFile(filepath.Join("..", "..", "templates", "resources", "workspace.md.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("A server before MLflow %s stores a relative path as a root.", capability.WorkspaceRootChecked())
	if page := strings.Join(strings.Fields(string(template)), " "); !strings.Contains(page, want) {
		t.Errorf("the page of the resource does not say %q", want)
	}
}

// What a look can find in a workspace, kind by kind as the requests of the
// look bring it in, is what the page of the resource lists as counting, and
// what the sentence of the provider says it asked for. A kind that is new
// to the look has a request that is new to it, which has no entry here.
func TestWorkspacePageNamesEveryKindOfTheLook(t *testing.T) {
	const withData, tombstone = "2 probe-gone-deleted-2 deleted", "7 another-deleted-7 deleted"
	server := &scripted{t: t, workspaces: true, auth: true}
	holding(t, server, "1 probe-active active", "3 probe-third deleted", withData, tombstone).
		on(runsRoute, ok(recorded(t, "runs-search-one.json")), emptyObject(t)).
		on(modelsSearchRoute, ok(recorded(t, "registered-models-search-last.json")), ok(recorded(t, "registered-models-search-prompts.json"))).
		on(datasetsSearchRoute, ok(recorded(t, "datasets-search.json"))).
		on(webhookListRoute, ok(recorded(t, "webhook-list-last.json"))).
		on(secretListRoute, secretsListed("probe-secret")).
		on(definitionListRoute, ok(recorded(t, "gateway-model-definition-list.json"))).
		on(endpointListRoute, ok(recorded(t, "gateway-endpoint-list.json"))).
		on(budgetListRoute, ok(recorded(t, "gateway-budget-policy-list-last.json"))).
		on(guardrailListRoute, ok(recorded(t, "gateway-guardrails-list-last.json"))).
		on(mcpServerListRoute, ok(recorded(t, "mcp-servers-list-last.json"))).
		on(skillListRoute, ok(recorded(t, "skills-list-last.json")))
	// The kinds each request of a look brings in, in the order of look().
	brings := [][]string{
		{"experiments", "deleted experiments that hold data", "experiments that were deleted on the server"},
		{"registered models"}, {"prompts"}, {"evaluation datasets"}, {"webhooks"}, {"gateway secrets"}, {"model definitions"},
		{"endpoints"}, {"budget policies"}, {"guardrails"}, {"MCP servers"}, {"skills"},
	}
	if len(brings) != len(look()) {
		t.Fatalf("a look has %d requests, and %d of them have their kinds here", len(look()), len(brings))
	}
	mlflow, err := client.New(client.Config{TrackingURI: server.start()})
	if err != nil {
		t.Fatal(err)
	}
	info, err := mlflow.Server(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	content, err := lookInto(t.Context(), mlflow.InWorkspace(probeWorkspace), info)
	if err != nil {
		t.Fatal(err)
	}
	found := make([]string, len(content.kinds))
	for i, kind := range content.kinds {
		found[i] = kind.many
	}
	if want := slices.Concat(brings...); !slices.Equal(found, want) {
		t.Fatalf("a look into a workspace with something of every kind found\n  %q\nwant\n  %q", found, want)
	}
	if !slices.Equal(content.tombstones, []string{"another-deleted-7"}) {
		t.Errorf("the experiments that a destroy left: %q, want the one that holds nothing", content.tombstones)
	}

	template, err := os.ReadFile(filepath.Join("..", "..", "templates", "resources", "workspace.md.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	const from, to = "Everything else counts, and is named by the error of a `RESTRICT` destroy:", "An experiment that was destroyed with"
	_, rest, ok := strings.Cut(string(template), from)
	list, _, closed := strings.Cut(rest, to)
	if !ok || !closed {
		t.Fatalf("the page of the resource has no list between %q and %q", from, to)
	}
	list = strings.Join(strings.Fields(list), " ")
	for _, kind := range found {
		if !strings.Contains(list, kind) {
			t.Errorf("the page of the resource does not list %q among what counts:\n%s", kind, list)
		}
		// The sentence names the objects of the gateway together, and the
		// experiments once.
		if asked := strings.TrimPrefix(kind, "gateway "); !strings.Contains(kind, "deleted") && !strings.Contains(listedKinds, asked) {
			t.Errorf("listedKinds does not name %q: %s", asked, listedKinds)
		}
	}
	// A kind with a table of its own is one whose names a move compares.
	for _, table := range comparedTables {
		if !strings.Contains(list, table) {
			t.Errorf("the page of the resource does not list %q, a table of comparedTables:\n%s", table, list)
		}
	}
}
