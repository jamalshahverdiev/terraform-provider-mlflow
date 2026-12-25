package provider

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

const (
	experimentType = "mlflow_experiment"

	createRoute    = "POST /api/2.0/mlflow/experiments/create"
	getRoute       = "GET /api/2.0/mlflow/experiments/get"
	getByNameRoute = "GET /api/2.0/mlflow/experiments/get-by-name"
	renameRoute    = "POST /api/2.0/mlflow/experiments/update"
	deleteRoute    = "POST /api/2.0/mlflow/experiments/delete"
	restoreRoute   = "POST /api/2.0/mlflow/experiments/restore"
	setTagRoute    = "POST /api/2.0/mlflow/experiments/set-experiment-tag"
	deleteTagRoute = "POST /api/2.0/mlflow/experiments/delete-experiment-tag"
	runsRoute      = "POST /api/2.0/mlflow/runs/search"
	tracesRoute    = "POST /api/3.0/mlflow/traces/search"
	modelsRoute    = "POST /api/2.0/mlflow/logged-models/search"
	versionRoute   = "GET /version"
	// The question whether the server has the workspace of a provider that
	// names none: the request carries no header, as the questions about what
	// the server is, and comes after them.
	defaultWorkspaceAsked = "/version"
)

// tofuNote is what follows the import command in every error that prints
// it.
const tofuNote = "With OpenTofu the command is `tofu import`, with the same arguments."

// The experiments of the recorded answers, as the state holds them.
const (
	probeID       = "23"
	probeName     = "probe-experiment"
	probeLocation = "s3://probe-bucket/experiments"
	probeCreated  = int64(1797019493085)
)

// probeState is the state of the experiment of experiment-get.json.
func probeState(changes attributes) attributes {
	state := attributes{
		"id": probeID, "name": probeName, "artifact_location": probeLocation,
		"tags": map[string]string{"empty": "", "team": "a"}, "force_destroy": false,
		"workspace": "default", "lifecycle_stage": "active", "creation_time": probeCreated,
	}
	maps.Copy(state, changes)
	return state
}

// experimentBody is the answer to a read of the experiment of the state,
// in the forms the tests need and no recording has.
func experimentBody(name, stage string, created int64, tags map[string]string) string {
	list := make([]string, 0, len(tags))
	for key, value := range tags {
		list = append(list, fmt.Sprintf(`{"key":%q,"value":%q}`, key, value))
	}
	slices.Sort(list)
	return fmt.Sprintf(`{"experiment":{"experiment_id":%q,"name":%q,"artifact_location":%q,"lifecycle_stage":%q,`+
		`"last_update_time":%d,"creation_time":%d,"tags":[%s],"workspace":"default"}}`,
		probeID, name, probeLocation, stage, created, created, strings.Join(list, ","))
}

func notFound(t *testing.T) answer {
	t.Helper()
	return answer{status: http.StatusNotFound, body: recorded(t, "not-found.json")}
}

func forbidden(t *testing.T) answer {
	t.Helper()
	return answer{status: http.StatusForbidden, body: recorded(t, "forbidden.txt")}
}

// wantDiagnostics checks the errors and warnings of a call: each wanted
// text has to be in them, and nothing of what a server's database printed.
func wantDiagnostics(t *testing.T, diagnostics []*tfprotov6.Diagnostic, wanted ...string) {
	t.Helper()
	got := texts(diagnostics)
	if len(wanted) == 0 && got != "" {
		t.Errorf("diagnostics = %q, want none", got)
	}
	for _, want := range wanted {
		if !strings.Contains(got, want) {
			t.Errorf("the diagnostics lack %q:\n%s", want, got)
		}
	}
	for _, leak := range []string{"[SQL", "INSERT INTO", "UPDATE experiments", "parameters", "sqlalche.me"} {
		if strings.Contains(got, leak) {
			t.Errorf("the diagnostics carry %q, a piece of the statement the server's database printed:\n%s", leak, got)
		}
	}
	// What a database says about a name that is taken, or that it will
	// not store: the provider asks who holds the name and says that.
	for _, leak := range []string{
		"IntegrityError", "UniqueViolation", "UNIQUE constraint", "duplicate key", "StringDataRightTruncation",
	} {
		if strings.Contains(got, leak) {
			t.Errorf("the diagnostics carry %q, the words of the server's database about a name:\n%s", leak, got)
		}
	}
}

// wantAbsent checks that the diagnostics say none of the given things.
func wantAbsent(t *testing.T, diagnostics []*tfprotov6.Diagnostic, unwanted ...string) {
	t.Helper()
	got := texts(diagnostics)
	for _, text := range unwanted {
		if strings.Contains(got, text) {
			t.Errorf("the diagnostics say %q, which is not true here:\n%s", text, got)
		}
	}
}

// stateHint is what an error about a missing workspace says of a resource
// that is in the state, and must not say of anything else.
const stateHint = "The experiment is kept in the Terraform state."

func wantRequests(t *testing.T, server *scripted, want ...string) {
	t.Helper()
	if got := server.requests(); !slices.Equal(got, want) {
		t.Errorf("the provider sent\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func wantState(t *testing.T, got, want attributes) {
	t.Helper()
	if got.String() != want.String() {
		t.Errorf("state =\n  %s\nwant\n  %s", got, want)
	}
}

func TestExperimentCreate(t *testing.T) {
	config := attributes{
		"name": probeName, "artifact_location": probeLocation, "tags": map[string]string{"team": "a", "empty": ""},
	}
	const createRequest = `POST experiments/create {"name":"probe-experiment","artifact_location":` +
		`"s3://probe-bucket/experiments","tags":[{"key":"empty","value":""},{"key":"team","value":"a"}]}`
	const lookup = "experiments/get-by-name?experiment_name=probe-experiment"
	badGateway := answer{status: http.StatusBadGateway, body: "<html><head><title>502 Bad Gateway</title></head></html>"}
	tests := []struct {
		name       string
		workspaces bool
		// provider is the workspace of the provider block.
		provider     string
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "created: the state is what the server returns",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, ok(recorded(t, "experiment-create.json"))).on(getRoute, ok(recorded(t, "experiment-get.json")))
			},
			wantState:    probeState(nil),
			wantRequests: []string{createRequest, "experiments/get?experiment_id=23"},
		},
		{
			name: "created: every attribute of the state is the server's, the name too, and none the plan's",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, ok(recorded(t, "experiment-create.json"))).
					on(getRoute, ok(experimentBody("as-the-server-has-it", "active", probeCreated, map[string]string{"team": "z"})))
			},
			wantState:    probeState(attributes{"name": "as-the-server-has-it", "tags": map[string]string{"team": "z"}}),
			wantRequests: []string{createRequest, "experiments/get?experiment_id=23"},
		},
		{
			name:   "created without tags and without a location",
			config: attributes{"name": "probe-plain"},
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, ok(`{"experiment_id":"24"}`)).on(getRoute, ok(recorded(t, "experiment-get-no-tags.json")))
			},
			wantState: attributes{
				"id": "24", "name": "probe-plain", "artifact_location": "mlflow-artifacts:/24", "tags": nil,
				"force_destroy": false, "workspace": "default", "lifecycle_stage": "active", "creation_time": int64(1797019493131),
			},
			wantRequests: []string{`POST experiments/create {"name":"probe-plain"}`, "experiments/get?experiment_id=24"},
		},
		{
			name: "the name is held by an active experiment",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, answer{status: 400, body: recorded(t, "already-exists.json")}).
					on(getByNameRoute, ok(recorded(t, "experiment-get.json")))
			},
			wantRequests: []string{createRequest, lookup},
			wantErrors: []string{
				"The experiment already exists",
				`An experiment named "probe-experiment" already exists with the id 23.`,
				"terraform import mlflow_experiment.<name> 23\n", tofuNote,
			},
		},
		{
			name: "the name is held by a deleted experiment",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, answer{status: 400, body: recorded(t, "already-exists.json")}).
					on(getByNameRoute, ok(recorded(t, "experiment-get-deleted.json")))
			},
			wantRequests: []string{createRequest, lookup},
			wantErrors: []string{
				"The name belongs to a deleted experiment",
				`An experiment named "probe-experiment" exists with the id 24 and is deleted.`,
				"terraform import mlflow_experiment.<name> 24\n", tofuNote,
				"mlflow experiments restore --experiment-id 24",
				"mlflow gc --experiment-ids 24",
			},
		},
		{
			name: "the name is held, on PostgreSQL and with workspaces: the import ID names the workspace",
			// The server refuses a location here, so the plan has none.
			workspaces: true, config: attributes{"name": probeName, "workspace": "probe-ws"},
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, answer{status: 400, body: recorded(t, "experiment-already-exists-postgres.json")}).
					on(getByNameRoute, ok(recorded(t, "experiment-get-workspace.json")))
			},
			wantRequests: []string{
				`POST experiments/create {"name":"probe-experiment"} [in probe-ws]`, lookup + " [in probe-ws]",
			},
			wantErrors: []string{"The experiment already exists", "terraform import mlflow_experiment.<name> probe-ws/17\n"},
		},
		{
			name: "the name is said to be held, and nothing holds it",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, answer{status: 400, body: recorded(t, "already-exists.json")}).
					on(getByNameRoute, answer{status: 404, body: recorded(t, "experiment-get-by-name-not-found.json")})
			},
			wantRequests: []string{createRequest, lookup},
			wantErrors: []string{
				"Cannot create the experiment",
				`The server answered that an experiment named "probe-experiment" already exists, and holds none of that name`,
				"Apply again.",
			},
		},
		{
			// What a user with a role in a workspace gets for the
			// experiment of somebody else there.
			name: "the name is held by an experiment the provider's user may not read",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, answer{status: 400, body: recorded(t, "already-exists.json")}).on(getByNameRoute, forbidden(t))
			},
			wantRequests: []string{createRequest, lookup},
			wantErrors: []string{
				"Cannot create the experiment",
				`The server answered that an experiment named "probe-experiment" already exists. The provider then looked for it`,
				"GET /api/2.0/mlflow/experiments/get-by-name: HTTP 403", "The server refuses this to the provider's user.",
			},
			wantAbsent: []string{"sqlite3", "Experiment(name="},
		},
		{
			name: "the answer was lost, and the lookup fails too",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, badGateway).on(getByNameRoute, forbidden(t))
			},
			wantRequests: []string{createRequest, lookup},
			wantErrors: []string{
				"Cannot create the experiment", "HTTP 502", "the server may have applied the request all the same",
				`The provider then looked for the experiment that holds the name "probe-experiment", and that failed too`,
				"HTTP 403",
			},
		},
		{
			name: "the answer was lost and the experiment exists: sent once, looked up, not taken over",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, badGateway).on(getByNameRoute, ok(recorded(t, "experiment-get.json")))
			},
			wantRequests: []string{createRequest, lookup},
			wantErrors: []string{
				"The creation of the experiment was not confirmed",
				"HTTP 502", "the server may have applied the request all the same",
				`The server now holds an experiment named "probe-experiment" with the id 23.`,
				"terraform import mlflow_experiment.<name> 23\n", tofuNote,
			},
		},
		{
			name: "the answer was lost and the name is held by a deleted experiment",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, badGateway).on(getByNameRoute, ok(recorded(t, "experiment-get-deleted.json")))
			},
			wantRequests: []string{createRequest, lookup},
			wantErrors: []string{
				"The creation of the experiment was not confirmed",
				`The server now holds an experiment named "probe-experiment" with the id 24, which is deleted.`,
				"terraform import mlflow_experiment.<name> 24\n",
			},
		},
		{
			name: "the answer was lost and the experiment does not exist",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, badGateway).
					on(getByNameRoute, answer{status: 404, body: recorded(t, "experiment-get-by-name-not-found.json")})
			},
			wantRequests: []string{createRequest, lookup},
			wantErrors: []string{
				"Cannot create the experiment", "HTTP 502",
				`The server holds no experiment named "probe-experiment", so the request was not applied. Apply again.`,
			},
		},
		{
			name: "MLflow's own 503, which the auth app sends for an experiment it has stored",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, answer{status: 503, body: recorded(t, "temporarily-unavailable.json")}).
					on(getByNameRoute, ok(recorded(t, "experiment-get.json")))
			},
			wantRequests: []string{createRequest, lookup},
			wantErrors:   []string{"The creation of the experiment was not confirmed", "terraform import mlflow_experiment.<name> 23\n"},
		},
		{
			name: "created, and the read after it is refused: the experiment is in the state all the same",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, ok(recorded(t, "experiment-create.json"))).on(getRoute, forbidden(t))
			},
			wantState: attributes{
				"id": probeID, "name": probeName, "artifact_location": probeLocation,
				"tags": map[string]string{"empty": "", "team": "a"}, "force_destroy": false,
				"workspace": nil, "lifecycle_stage": "active", "creation_time": nil,
			},
			wantRequests: []string{createRequest, "experiments/get?experiment_id=23"},
			wantErrors: []string{
				"The experiment was created and could not be read",
				`The experiment "probe-experiment" was created with the id 23`, "Permission denied", "terraform untaint",
			},
		},
		{
			name:   "created and not read, without a location: what the server chose is not known",
			config: attributes{"name": probeName},
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, ok(recorded(t, "experiment-create.json"))).
					on(getRoute, answer{status: 502, body: "<html><title>502 Bad Gateway</title></html>"})
			},
			wantState: attributes{
				"id": probeID, "name": probeName, "artifact_location": nil, "tags": nil, "force_destroy": false,
				"workspace": nil, "lifecycle_stage": "active", "creation_time": nil,
			},
			wantRequests: []string{`POST experiments/create {"name":"probe-experiment"}`, "experiments/get?experiment_id=23"},
			wantErrors:   []string{"The experiment was created and could not be read", "HTTP 502"},
		},
		{
			name:   "the server stored another location than it was sent",
			config: attributes{"name": probeName, "artifact_location": "s3://probe-bucket/other"},
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, ok(recorded(t, "experiment-create.json"))).on(getRoute, ok(recorded(t, "experiment-get.json")))
			},
			// With what the server holds, which is all of its tags outside
			// MLflow's namespace: the state does not repeat the plan.
			wantState: probeState(nil),
			wantRequests: []string{
				`POST experiments/create {"name":"probe-experiment","artifact_location":"s3://probe-bucket/other"}`,
				"experiments/get?experiment_id=23",
			},
			wantErrors: []string{
				"The server stored another location",
				`the server stored the artifact location "s3://probe-bucket/experiments" instead of "s3://probe-bucket/other"`,
			},
		},
		{
			name:         "a refusal of the auth app, in plain text",
			script:       func(t *testing.T, server *scripted) { server.on(createRoute, forbidden(t)) },
			wantErrors:   []string{"Cannot create the experiment", "Permission denied", "The server refuses this to the provider's user."},
			wantRequests: []string{createRequest},
		},
		{
			name: "a server without the route",
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, answer{status: 404, body: recorded(t, "missing-route.html")})
			},
			wantErrors:   []string{"Cannot create the experiment", `HTTP 404, and the body is not an MLflow error: an HTML page titled "404 Not Found"`},
			wantRequests: []string{createRequest},
		},
		{
			// Nothing is in the state, so nothing is said about it.
			name:       "a workspace the server does not have, named by the resource",
			workspaces: true, config: attributes{"name": probeName, "workspace": "team-a"},
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, answer{status: 404, body: recorded(t, "workspace-not-found.json")})
			},
			wantRequests: []string{`POST experiments/create {"name":"probe-experiment"} [in team-a]`},
			wantErrors: []string{
				"Cannot create the experiment", `the workspace "team-a", which the server does not have`,
				"The workspace is the one the workspace attribute of this resource names.",
			},
			wantAbsent: []string{stateHint, "terraform state rm"},
		},
		{
			name:       "a workspace the server does not have, the provider's",
			workspaces: true, provider: "team-a", config: attributes{"name": probeName},
			script: func(t *testing.T, server *scripted) {
				server.on(createRoute, answer{status: 404, body: recorded(t, "workspace-not-found.json")})
			},
			wantRequests: []string{`POST experiments/create {"name":"probe-experiment"} [in team-a]`},
			wantErrors: []string{
				"Cannot create the experiment", `the workspace "team-a", which the server does not have`,
				"The workspace is the one of the provider configuration: its workspace attribute, or the MLFLOW_WORKSPACE",
			},
			wantAbsent: []string{stateHint, "terraform state rm"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			tc.script(t, server)
			var settings map[string]any
			if tc.provider != "" {
				settings = map[string]any{"workspace": tc.provider}
			}
			mlflow := server.configured(settings)
			wanted := tc.config
			if wanted == nil {
				wanted = config
			}
			state, diagnostics := mlflow.apply(experimentType, nil, wanted)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestExperimentRead(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		answer     func(t *testing.T) answer
		// wantState nil: the resource left the state.
		wantState   attributes
		wantRequest string
		wantErrors  []string
		wantAbsent  []string
	}{
		{
			name:        "as it was",
			state:       probeState(nil),
			answer:      func(t *testing.T) answer { return ok(recorded(t, "experiment-get.json")) },
			wantState:   probeState(nil),
			wantRequest: "experiments/get?experiment_id=23",
		},
		{
			name:  "renamed and retagged on the server; the tags of MLflow's namespace are left out",
			state: probeState(nil),
			answer: func(*testing.T) answer {
				return ok(experimentBody("renamed", "active", probeCreated, map[string]string{
					"team": "z", "added": "x", "mlflow.note.content": "written in the UI",
				}))
			},
			wantState:   probeState(attributes{"name": "renamed", "tags": map[string]string{"team": "z", "added": "x"}}),
			wantRequest: "experiments/get?experiment_id=23",
		},
		{
			name:  "a tag of MLflow's namespace that the configuration manages",
			state: probeState(attributes{"tags": map[string]string{"mlflow.note.content": "from the configuration"}}),
			answer: func(*testing.T) answer {
				return ok(experimentBody(probeName, "active", probeCreated, map[string]string{
					"mlflow.note.content": "written in the UI", "mlflow.experimentType": "MLFLOW_EXPERIMENT",
				}))
			},
			wantState:   probeState(attributes{"tags": map[string]string{"mlflow.note.content": "written in the UI"}}),
			wantRequest: "experiments/get?experiment_id=23",
		},
		{
			name:  "no tags left: an empty map stays one",
			state: probeState(attributes{"tags": map[string]string{}}),
			answer: func(*testing.T) answer {
				return ok(experimentBody(probeName, "active", probeCreated, map[string]string{"mlflow.x": "y"}))
			},
			wantState:   probeState(attributes{"tags": map[string]string{}}),
			wantRequest: "experiments/get?experiment_id=23",
		},
		{
			name:  "no tags left: null stays null",
			state: probeState(attributes{"tags": nil}),
			answer: func(*testing.T) answer {
				return ok(experimentBody(probeName, "active", probeCreated, nil))
			},
			wantState:   probeState(attributes{"tags": nil}),
			wantRequest: "experiments/get?experiment_id=23",
		},
		{
			name:  "deleted on the server: kept in the state, as deleted",
			state: probeState(nil),
			answer: func(*testing.T) answer {
				return ok(experimentBody(probeName, "deleted", probeCreated, map[string]string{"team": "a", "empty": ""}))
			},
			wantState:   probeState(attributes{"lifecycle_stage": "deleted"}),
			wantRequest: "experiments/get?experiment_id=23",
		},
		{
			name:        "gone: MLflow says that the experiment does not exist",
			state:       probeState(nil),
			answer:      notFound,
			wantRequest: "experiments/get?experiment_id=23",
		},
		{
			name:  "the id belongs to an experiment that was created at another time",
			state: probeState(nil),
			answer: func(*testing.T) answer {
				return ok(experimentBody("somebody-elses", "active", probeCreated+7919, nil))
			},
			wantRequest: "experiments/get?experiment_id=23",
		},
		{
			name:        "just imported: the id as it was typed, no creation time yet, and the server's spelling of the id",
			state:       attributes{"id": "023", "force_destroy": false},
			answer:      func(t *testing.T) answer { return ok(recorded(t, "experiment-get.json")) },
			wantState:   probeState(nil),
			wantRequest: "experiments/get?experiment_id=023",
		},
		{
			name:  "a 404 page is not an experiment that is gone",
			state: probeState(nil),
			answer: func(t *testing.T) answer {
				return answer{status: http.StatusNotFound, body: recorded(t, "missing-route.html")}
			},
			wantState:   probeState(nil),
			wantRequest: "experiments/get?experiment_id=23",
			wantErrors:  []string{"Cannot read the experiment", `HTTP 404, and the body is not an MLflow error: an HTML page titled "404 Not Found"`},
		},
		{
			name:        "a refusal is not an experiment that is gone",
			state:       probeState(nil),
			answer:      forbidden,
			wantState:   probeState(nil),
			wantRequest: "experiments/get?experiment_id=23",
			wantErrors: []string{
				"Cannot read the experiment", "HTTP 403", "Permission denied",
				"the app answers in the same words for an experiment that no longer exists",
			},
		},
		{
			name:       "a workspace that is not found is not an experiment that is gone",
			workspaces: true,
			state:      probeState(attributes{"workspace": "team-a"}),
			answer: func(t *testing.T) answer {
				return answer{status: http.StatusNotFound, body: recorded(t, "workspace-not-found.json")}
			},
			wantState:   probeState(attributes{"workspace": "team-a"}),
			wantRequest: "experiments/get?experiment_id=23 [in team-a]",
			wantErrors: []string{
				"Cannot read the experiment", `the request was sent to the workspace "team-a", which the server does not have`,
				stateHint, "terraform state rm",
			},
		},
		{
			// The read that completes an import: nothing is in the state
			// yet, and nothing is kept when it fails.
			name:       "just imported, with a workspace the server does not have in the import ID",
			workspaces: true,
			state:      attributes{"id": "23", "workspace": "team-a", "force_destroy": false},
			answer: func(t *testing.T) answer {
				return answer{status: http.StatusNotFound, body: recorded(t, "workspace-not-found.json")}
			},
			wantRequest: "experiments/get?experiment_id=23 [in team-a]",
			wantErrors: []string{
				"Cannot read the experiment", `the workspace "team-a", which the server does not have`,
				"The workspace is the one the import ID names, in front of the slash.",
			},
			wantAbsent: []string{stateHint, "terraform state rm"},
		},
		{
			name:        "read in the workspace of the state, and gone from it",
			workspaces:  true,
			state:       probeState(attributes{"workspace": "probe-ws"}),
			answer:      notFound,
			wantRequest: "experiments/get?experiment_id=23 [in probe-ws]",
		},
		{
			name:  "an answer that is not MLflow's",
			state: probeState(nil),
			answer: func(*testing.T) answer {
				return ok("<html><title>Sign in</title></html>")
			},
			wantState:   probeState(nil),
			wantRequest: "experiments/get?experiment_id=23",
			wantErrors:  []string{"Cannot read the experiment", "the answer is not the JSON MLflow sends"},
		},
		{
			name:  "a busy server",
			state: probeState(nil),
			answer: func(t *testing.T) answer {
				return answer{status: http.StatusServiceUnavailable, body: recorded(t, "temporarily-unavailable.json")}
			},
			wantState:   probeState(nil),
			wantRequest: "experiments/get?experiment_id=23",
			wantErrors:  []string{"Cannot read the experiment", "HTTP 503 TEMPORARILY_UNAVAILABLE"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := (&scripted{t: t, workspaces: tc.workspaces}).on(getRoute, tc.answer(t))
			// The provider's own workspace is another one: the read has to
			// go where the state says.
			var settings map[string]any
			if tc.workspaces {
				settings = map[string]any{"workspace": "elsewhere"}
			}
			state, diagnostics := server.configured(settings).refresh(experimentType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if len(tc.wantErrors) == 0 {
				// With an error the framework hands back what it was given.
				wantState(t, state, tc.wantState)
			}
			wantRequests(t, server, tc.wantRequest)
		})
	}
}

func TestExperimentUpdate(t *testing.T) {
	active := func(t *testing.T) answer { return ok(recorded(t, "experiment-get.json")) }
	empty := func(t *testing.T) answer { return ok(recorded(t, "empty.json")) }
	const read = "experiments/get?experiment_id=23"
	renameTaken := func(t *testing.T) answer {
		return answer{status: 400, body: recorded(t, "experiment-rename-taken.json")}
	}
	tests := []struct {
		name         string
		workspaces   bool
		state        attributes
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			// The provider works elsewhere, and the plan does not move the
			// experiment because the resource names its workspace.
			name:       "in the workspace of the state, whatever the provider works in",
			workspaces: true,
			state:      probeState(attributes{"workspace": "probe-ws"}),
			config: attributes{
				"name": "renamed", "workspace": "probe-ws", "tags": map[string]string{"empty": "", "team": "b"},
			},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t), ok(experimentBody("renamed", "active", probeCreated,
					map[string]string{"empty": "", "team": "b"}))).on(renameRoute, empty(t)).on(setTagRoute, empty(t))
			},
			// The scripted server reports "default" for the experiment.
			wantState: probeState(attributes{"name": "renamed", "tags": map[string]string{"empty": "", "team": "b"}}),
			wantRequests: []string{
				read + " [in probe-ws]", `POST experiments/update {"experiment_id":"23","new_name":"renamed"} [in probe-ws]`,
				`POST experiments/set-experiment-tag {"experiment_id":"23","key":"team","value":"b"} [in probe-ws]`,
				read + " [in probe-ws]",
			},
		},
		{
			name:   "a new name and other tags: one call for each key that differs",
			state:  probeState(nil),
			config: attributes{"name": "renamed", "tags": map[string]string{"team": "b", "empty": "", "added": "x"}},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t), ok(experimentBody("renamed", "active", probeCreated,
					map[string]string{"team": "b", "empty": "", "added": "x"}))).
					on(renameRoute, empty(t)).on(setTagRoute, empty(t))
			},
			wantState: probeState(attributes{"name": "renamed", "tags": map[string]string{"team": "b", "empty": "", "added": "x"}}),
			wantRequests: []string{
				read, `POST experiments/update {"experiment_id":"23","new_name":"renamed"}`,
				`POST experiments/set-experiment-tag {"experiment_id":"23","key":"added","value":"x"}`,
				`POST experiments/set-experiment-tag {"experiment_id":"23","key":"team","value":"b"}`,
				read,
			},
		},
		{
			name:   "a tag leaves the configuration; one that is gone already is no error",
			state:  probeState(nil),
			config: attributes{"name": probeName},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t), ok(experimentBody(probeName, "active", probeCreated, nil))).
					on(deleteTagRoute, empty(t), answer{status: 404, body: recorded(t, "experiment-tag-not-found.json")})
			},
			wantState: probeState(attributes{"tags": nil}),
			wantRequests: []string{
				read, `POST experiments/delete-experiment-tag {"experiment_id":"23","key":"empty"}`,
				`POST experiments/delete-experiment-tag {"experiment_id":"23","key":"team"}`, read,
			},
		},
		{
			name:   "tags of MLflow's namespace: removed when the state managed it, left alone otherwise",
			state:  probeState(attributes{"tags": map[string]string{"mlflow.note.content": "managed", "team": "a"}}),
			config: attributes{"name": probeName, "tags": map[string]string{"team": "a"}},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute,
					ok(experimentBody(probeName, "active", probeCreated, map[string]string{
						"mlflow.note.content": "managed", "mlflow.experimentType": "MLFLOW_EXPERIMENT", "team": "a", "stray": "s",
					})),
					ok(experimentBody(probeName, "active", probeCreated, map[string]string{
						"mlflow.experimentType": "MLFLOW_EXPERIMENT", "team": "a",
					}))).on(deleteTagRoute, empty(t))
			},
			wantState: probeState(attributes{"tags": map[string]string{"team": "a"}}),
			wantRequests: []string{
				read, `POST experiments/delete-experiment-tag {"experiment_id":"23","key":"mlflow.note.content"}`,
				`POST experiments/delete-experiment-tag {"experiment_id":"23","key":"stray"}`, read,
			},
		},
		{
			name:   "deleted on the server: restored first, then renamed back",
			state:  probeState(attributes{"lifecycle_stage": "deleted", "name": "renamed-in-the-ui"}),
			config: attributes{"name": probeName, "artifact_location": probeLocation, "tags": map[string]string{"empty": "", "team": "a"}},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute,
					ok(experimentBody("renamed-in-the-ui", "deleted", probeCreated, map[string]string{"empty": "", "team": "a"})),
					active(t)).on(restoreRoute, empty(t)).on(renameRoute, empty(t))
			},
			wantState: probeState(nil),
			wantRequests: []string{
				read, `POST experiments/restore {"experiment_id":"23"}`,
				`POST experiments/update {"experiment_id":"23","new_name":"probe-experiment"}`, read,
			},
		},
		{
			name:         "only the switch for the destroy: nothing is sent but the read",
			state:        probeState(nil),
			config:       attributes{"name": probeName, "tags": map[string]string{"empty": "", "team": "a"}, "force_destroy": true},
			script:       func(t *testing.T, server *scripted) { server.on(getRoute, active(t)) },
			wantState:    probeState(attributes{"force_destroy": true}),
			wantRequests: []string{read},
		},
		{
			name:   "the new name is held by an active experiment",
			state:  probeState(nil),
			config: attributes{"name": "probe-plain", "tags": map[string]string{"empty": "", "team": "a"}},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(renameRoute, renameTaken(t)).
					on(getByNameRoute, ok(recorded(t, "experiment-get-no-tags.json")))
			},
			wantRequests: []string{
				read, `POST experiments/update {"experiment_id":"23","new_name":"probe-plain"}`,
				"experiments/get-by-name?experiment_name=probe-plain",
			},
			wantErrors: []string{
				"The name is in use",
				`The experiment 23 cannot be renamed to "probe-plain": that name belongs to the experiment 24. Choose another name.`,
			},
		},
		{
			name:   "the new name is held by a deleted experiment, on PostgreSQL",
			state:  probeState(nil),
			config: attributes{"name": "probe-plain", "tags": map[string]string{"empty": "", "team": "a"}},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).
					on(renameRoute, answer{status: 400, body: recorded(t, "experiment-rename-taken-postgres.json")}).
					on(getByNameRoute, ok(recorded(t, "experiment-get-deleted.json")))
			},
			wantRequests: []string{
				read, `POST experiments/update {"experiment_id":"23","new_name":"probe-plain"}`,
				"experiments/get-by-name?experiment_name=probe-plain",
			},
			wantErrors: []string{
				"The name is in use",
				`that name belongs to the experiment 24, which is deleted.`, "mlflow gc --experiment-ids 24",
			},
		},
		{
			name:   "the database refused the name for another reason: nobody holds it",
			state:  probeState(nil),
			config: attributes{"name": "probe-plain", "tags": map[string]string{"empty": "", "team": "a"}},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).
					on(renameRoute, answer{status: 400, body: recorded(t, "experiment-name-too-long-postgres.json")}).
					on(getByNameRoute, answer{status: 404, body: recorded(t, "experiment-get-by-name-not-found.json")})
			},
			wantRequests: []string{
				read, `POST experiments/update {"experiment_id":"23","new_name":"probe-plain"}`,
				"experiments/get-by-name?experiment_name=probe-plain",
			},
			wantErrors: []string{
				"Cannot rename the experiment",
				`The database of the MLflow server refused to rename the experiment 23 to "probe-plain", and no other ` +
					"experiment holds that name.",
			},
			wantAbsent: []string{"psycopg", "character varying"},
		},
		{
			// A lookup that returns the experiment itself must not end in
			// "that name belongs to the experiment 23".
			name:   "the database refused the name, and its holder is the experiment itself",
			state:  probeState(nil),
			config: attributes{"name": "probe-plain", "tags": map[string]string{"empty": "", "team": "a"}},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(renameRoute, renameTaken(t)).
					on(getByNameRoute, ok(experimentBody("probe-plain", "active", probeCreated, nil)))
			},
			wantRequests: []string{
				read, `POST experiments/update {"experiment_id":"23","new_name":"probe-plain"}`,
				"experiments/get-by-name?experiment_name=probe-plain",
			},
			wantErrors: []string{"Cannot rename the experiment", "and no other experiment holds that name."},
			wantAbsent: []string{"The name is in use", "that name belongs to the experiment 23"},
		},
		{
			name:   "the name is refused, and the lookup of its holder fails",
			state:  probeState(nil),
			config: attributes{"name": "probe-plain", "tags": map[string]string{"empty": "", "team": "a"}},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(renameRoute, renameTaken(t)).on(getByNameRoute, forbidden(t))
			},
			wantRequests: []string{
				read, `POST experiments/update {"experiment_id":"23","new_name":"probe-plain"}`,
				"experiments/get-by-name?experiment_name=probe-plain",
			},
			wantErrors: []string{
				"Cannot rename the experiment", "as it does when another experiment holds the name",
				"The provider then looked for that experiment, and that failed",
				"GET /api/2.0/mlflow/experiments/get-by-name: HTTP 403", "The server refuses this to the provider's user.",
			},
			wantAbsent: []string{"sqlite3", "BAD_REQUEST"},
		},
		{
			name:         "a refusal of the auth app",
			state:        probeState(nil),
			config:       attributes{"name": "renamed", "tags": map[string]string{"empty": "", "team": "a"}},
			script:       func(t *testing.T, server *scripted) { server.on(getRoute, active(t)).on(renameRoute, forbidden(t)) },
			wantRequests: []string{read, `POST experiments/update {"experiment_id":"23","new_name":"renamed"}`},
			wantErrors:   []string{"Cannot rename the experiment", "Permission denied", "The server refuses this to the provider's user."},
		},
		{
			name:   "a tag cannot be written",
			state:  probeState(nil),
			config: attributes{"name": probeName, "tags": map[string]string{"empty": "", "team": "b"}},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).
					on(setTagRoute, answer{status: 400, body: recorded(t, "experiment-tag-value-too-long-3.14.0.json")})
			},
			wantRequests: []string{read, `POST experiments/set-experiment-tag {"experiment_id":"23","key":"team","value":"b"}`},
			wantErrors: []string{
				"Cannot change the tags of the experiment", "'value' exceeds the maximum length of 5000 characters",
			},
		},
		{
			name:         "a tag cannot be removed",
			state:        probeState(nil),
			config:       attributes{"name": probeName, "tags": map[string]string{"empty": ""}},
			script:       func(t *testing.T, server *scripted) { server.on(getRoute, active(t)).on(deleteTagRoute, forbidden(t)) },
			wantRequests: []string{read, `POST experiments/delete-experiment-tag {"experiment_id":"23","key":"team"}`},
			wantErrors:   []string{"Cannot change the tags of the experiment", "Permission denied"},
		},
		{
			name:         "gone since the plan",
			state:        probeState(nil),
			config:       attributes{"name": "renamed", "tags": map[string]string{"empty": "", "team": "a"}},
			script:       func(t *testing.T, server *scripted) { server.on(getRoute, notFound(t)) },
			wantRequests: []string{read},
			wantErrors: []string{
				"Cannot read the experiment", "The experiment was removed on the server since the plan was made.",
			},
		},
		{
			name:   "the id was given to another experiment since the plan: nothing of it is touched",
			state:  probeState(nil),
			config: attributes{"name": "renamed", "tags": map[string]string{"empty": "", "team": "a"}},
			script: func(_ *testing.T, server *scripted) {
				server.on(getRoute, ok(experimentBody("somebody-elses", "active", probeCreated+7919, nil)))
			},
			wantRequests: []string{read},
			wantErrors: []string{
				"The experiment was replaced on the server", `The id 23 now belongs to another experiment, "somebody-elses"`,
			},
		},
		{
			name:   "the restore fails",
			state:  probeState(attributes{"lifecycle_stage": "deleted"}),
			config: attributes{"name": probeName, "tags": map[string]string{"empty": "", "team": "a"}},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, ok(experimentBody(probeName, "deleted", probeCreated, map[string]string{"empty": "", "team": "a"}))).
					on(restoreRoute, forbidden(t))
			},
			wantRequests: []string{read, `POST experiments/restore {"experiment_id":"23"}`},
			wantErrors:   []string{"Cannot restore the experiment", "Permission denied"},
		},
		{
			name:   "changed, and the read after it fails",
			state:  probeState(nil),
			config: attributes{"name": "renamed", "tags": map[string]string{"empty": "", "team": "a"}},
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t), answer{status: 502, body: "<html><title>502 Bad Gateway</title></html>"}).
					on(renameRoute, empty(t))
			},
			wantRequests: []string{read, `POST experiments/update {"experiment_id":"23","new_name":"renamed"}`, read},
			wantErrors:   []string{"The experiment was changed and could not be read", "HTTP 502"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			tc.script(t, server)
			var settings map[string]any
			if tc.workspaces {
				settings = map[string]any{"workspace": "elsewhere"}
			}
			state, diagnostics := server.configured(settings).apply(experimentType, tc.state, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if len(tc.wantErrors) == 0 {
				wantState(t, state, tc.wantState)
			}
			// The plan asks nothing of the experiment; every request is
			// the apply's.
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestExperimentDelete(t *testing.T) {
	active := func(t *testing.T) answer { return ok(recorded(t, "experiment-get.json")) }
	empty := func(t *testing.T) answer { return ok(recorded(t, "empty.json")) }
	const (
		read       = "experiments/get?experiment_id=23"
		runs       = `POST runs/search {"experiment_ids":["23"],"max_results":1,"run_view_type":"ALL"}`
		traces     = `POST 3.0:traces/search {"locations":[{"type":"MLFLOW_EXPERIMENT","mlflow_experiment":{"experiment_id":"23"}}],"max_results":1}`
		models     = `POST logged-models/search {"experiment_ids":["23"],"max_results":1}`
		restore    = `POST experiments/restore {"experiment_id":"23"}`
		tombstone  = `POST experiments/update {"experiment_id":"23","new_name":"probe-experiment-deleted-23"}`
		softDelete = `POST experiments/delete {"experiment_id":"23"}`
	)
	long := strings.Repeat("n", 256)
	badGateway := answer{status: http.StatusBadGateway, body: "<html><head><title>502 Bad Gateway</title></head></html>"}
	// The experiment as somebody deleted it on the server, under its name,
	// and as a destroy leaves it.
	deletedByOthers := ok(experimentBody(probeName, "deleted", probeCreated, nil))
	asTombstone := func(stage string) answer {
		return ok(experimentBody("probe-experiment-deleted-23", stage, probeCreated, nil))
	}
	// holdsNothing answers the three questions about what an experiment
	// holds with nothing.
	holdsNothing := func(t *testing.T, server *scripted) *scripted {
		return server.on(runsRoute, empty(t)).on(tracesRoute, empty(t)).on(modelsRoute, empty(t))
	}
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		script     func(t *testing.T, server *scripted)
		// kept says that the experiment stays in the state.
		kept         bool
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name:  "empty: asked what it holds, renamed, deleted",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				holdsNothing(t, server).on(getRoute, active(t)).on(renameRoute, empty(t)).on(deleteRoute, empty(t))
			},
			wantRequests: []string{read, runs, traces, models, tombstone, softDelete},
		},
		{
			name:       "in the workspace of the state, whatever the provider works in",
			workspaces: true,
			state:      probeState(attributes{"workspace": "probe-ws"}),
			script: func(t *testing.T, server *scripted) {
				holdsNothing(t, server).on(getRoute, active(t)).on(renameRoute, empty(t)).on(deleteRoute, empty(t))
			},
			wantRequests: []string{
				read + " [in probe-ws]", runs + " [in probe-ws]", traces + " [in probe-ws]", models + " [in probe-ws]",
				tombstone + " [in probe-ws]", softDelete + " [in probe-ws]",
			},
		},
		{
			name:  "it holds a run: refused, and nothing is changed",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(runsRoute, ok(recorded(t, "runs-search-one.json")))
			},
			kept:         true,
			wantRequests: []string{read, runs},
			wantErrors: []string{
				"The experiment holds data",
				`The experiment "probe-experiment" holds at least one run and force_destroy is false.`,
				"set force_destroy = true",
			},
		},
		{
			name:  "it holds a run that is deleted, which comes back with the experiment: refused",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(runsRoute, ok(recorded(t, "runs-search-deleted.json")))
			},
			kept:         true,
			wantRequests: []string{read, runs},
			wantErrors:   []string{`The experiment "probe-experiment" holds at least one run and force_destroy is false.`},
		},
		{
			name:  "it holds a trace, as the newest release reports it",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(runsRoute, empty(t)).on(tracesRoute, ok(recorded(t, "traces-search-one.json")))
			},
			kept:         true,
			wantRequests: []string{read, runs, traces},
			wantErrors:   []string{`The experiment "probe-experiment" holds at least one trace and force_destroy is false.`},
		},
		{
			name:  "it holds a trace, as the oldest release reports it",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(runsRoute, empty(t)).
					on(tracesRoute, ok(recorded(t, "traces-search-one-3.14.0.json")))
			},
			kept:         true,
			wantRequests: []string{read, runs, traces},
			wantErrors:   []string{`holds at least one trace and force_destroy is false.`},
		},
		{
			// A model that was logged without a run: neither of the first
			// two questions finds it.
			name:  "it holds a logged model and nothing else: refused",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(runsRoute, empty(t)).on(tracesRoute, empty(t)).
					on(modelsRoute, ok(recorded(t, "logged-models-search-one.json")))
			},
			kept:         true,
			wantRequests: []string{read, runs, traces, models},
			wantErrors: []string{
				"The experiment holds data",
				`The experiment "probe-experiment" holds at least one logged model and force_destroy is false.`,
			},
		},
		{
			name:  "a page token without a run is no run",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				const onlyAToken = `{"next_page_token":"eyJvZmZzZXQiOiAxfQ=="}`
				server.on(getRoute, active(t)).on(runsRoute, ok(onlyAToken)).on(tracesRoute, ok(onlyAToken)).
					on(modelsRoute, ok(onlyAToken)).on(renameRoute, empty(t)).on(deleteRoute, empty(t))
			},
			wantRequests: []string{read, runs, traces, models, tombstone, softDelete},
		},
		{
			name:  "force_destroy: not asked what it holds",
			state: probeState(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(runsRoute, ok(recorded(t, "runs-search-one.json"))).
					on(renameRoute, empty(t)).on(deleteRoute, empty(t))
			},
			wantRequests: []string{read, tombstone, softDelete},
		},
		{
			name:  "whether it holds runs cannot be told: not destroyed",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(runsRoute, forbidden(t))
			},
			kept:         true,
			wantRequests: []string{read, runs},
			wantErrors:   []string{"Cannot tell whether the experiment holds runs", "Permission denied"},
		},
		{
			name:  "whether it holds traces cannot be told: not destroyed",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(runsRoute, empty(t)).
					on(tracesRoute, answer{status: 404, body: recorded(t, "missing-route.html")})
			},
			kept:         true,
			wantRequests: []string{read, runs, traces},
			wantErrors:   []string{"Cannot tell whether the experiment holds traces", "HTTP 404"},
		},
		{
			name:  "whether it holds logged models cannot be told: not destroyed",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(runsRoute, empty(t)).on(tracesRoute, empty(t)).on(modelsRoute, badGateway)
			},
			kept:         true,
			wantRequests: []string{read, runs, traces, models},
			wantErrors:   []string{"Cannot tell whether the experiment holds logged models", "HTTP 502"},
			// A search is no write, whatever its method.
			wantAbsent: []string{"may have applied"},
		},
		{
			name:  "a name as long as the column: the new name is cut to fit",
			state: probeState(attributes{"name": long, "force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, ok(experimentBody(long, "active", probeCreated, nil))).
					on(renameRoute, empty(t)).on(deleteRoute, empty(t))
			},
			wantRequests: []string{
				read,
				`POST experiments/update {"experiment_id":"23","new_name":"` + strings.Repeat("n", 245) + `-deleted-23"}`,
				softDelete,
			},
		},
		{
			name:  "renamed by an earlier destroy that failed after it: not renamed again",
			state: probeState(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, asTombstone("active")).on(deleteRoute, empty(t))
			},
			wantRequests: []string{read, softDelete},
		},
		{
			name:  "renamed and deleted by an earlier destroy whose last answer was lost: nothing is left to do",
			state: probeState(nil),
			script: func(_ *testing.T, server *scripted) {
				server.on(getRoute, asTombstone("deleted"))
			},
			wantRequests: []string{read},
		},
		{
			// Left as it is, it would keep its name for ever, and the
			// create of a replacement would fail on it.
			name:  "deleted on the server, under its name: restored, renamed and deleted again",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				holdsNothing(t, server).on(getRoute, deletedByOthers).on(restoreRoute, empty(t)).
					on(renameRoute, empty(t)).on(deleteRoute, empty(t))
			},
			wantRequests: []string{read, runs, traces, models, restore, tombstone, softDelete},
		},
		{
			name:  "deleted on the server, and it holds a run: refused before it is restored",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, deletedByOthers).on(runsRoute, ok(recorded(t, "runs-search-deleted.json")))
			},
			kept:         true,
			wantRequests: []string{read, runs},
			wantErrors: []string{
				`The experiment "probe-experiment" holds at least one run and force_destroy is false.`, "Nothing was changed.",
			},
		},
		{
			name:  "deleted on the server, with force_destroy: restored without a question",
			state: probeState(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, deletedByOthers).on(restoreRoute, empty(t)).on(renameRoute, empty(t)).on(deleteRoute, empty(t))
			},
			wantRequests: []string{read, restore, tombstone, softDelete},
		},
		{
			name:  "deleted on the server, and the restore is refused: the experiment stays in the state",
			state: probeState(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, deletedByOthers).on(restoreRoute, forbidden(t))
			},
			kept:         true,
			wantRequests: []string{read, restore},
			wantErrors: []string{
				"Cannot restore the experiment",
				`The experiment 23 was deleted on the server and still holds its name, "probe-experiment".`,
				"Permission denied", "The server refuses this to the provider's user.",
			},
		},
		{
			name:  "deleted on the server, restored, and the rename fails: the error says that it is active now",
			state: probeState(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, deletedByOthers).on(restoreRoute, empty(t)).on(renameRoute, badGateway)
			},
			kept:         true,
			wantRequests: []string{read, restore, tombstone},
			wantErrors: []string{
				"Cannot rename the experiment", "HTTP 502",
				"The experiment is active now. It had been deleted on the server before this destroy, and the provider " +
					"restored it in order to rename it.",
			},
		},
		{
			name:         "gone already",
			state:        probeState(nil),
			script:       func(t *testing.T, server *scripted) { server.on(getRoute, notFound(t)) },
			wantRequests: []string{read},
		},
		{
			name:  "the id belongs to another experiment now: that one is not touched",
			state: probeState(attributes{"force_destroy": true}),
			script: func(_ *testing.T, server *scripted) {
				server.on(getRoute, ok(experimentBody("somebody-elses", "active", probeCreated+7919, nil)))
			},
			wantRequests: []string{read},
		},
		{
			name:  "gone between the rename and the delete",
			state: probeState(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(renameRoute, empty(t)).on(deleteRoute, notFound(t))
			},
			wantRequests: []string{read, tombstone, softDelete},
		},
		{
			name:         "the read is refused: the experiment stays in the state",
			state:        probeState(nil),
			script:       func(t *testing.T, server *scripted) { server.on(getRoute, forbidden(t)) },
			kept:         true,
			wantRequests: []string{read},
			wantErrors:   []string{"Cannot read the experiment", "Permission denied"},
		},
		{
			name:  "a 404 page for the read is not an experiment that is gone",
			state: probeState(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, answer{status: 404, body: recorded(t, "missing-route.html")})
			},
			kept:         true,
			wantRequests: []string{read},
			wantErrors:   []string{"Cannot read the experiment", "HTTP 404"},
		},
		{
			name:  "the rename is refused: the experiment of another user",
			state: probeState(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(renameRoute, forbidden(t))
			},
			kept:         true,
			wantRequests: []string{read, tombstone},
			wantErrors:   []string{"Cannot rename the experiment", "The server refuses this to the provider's user."},
			wantAbsent:   []string{"It had been deleted on the server"},
		},
		{
			name:  "the delete is refused after the rename",
			state: probeState(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t)).on(renameRoute, empty(t)).on(deleteRoute, forbidden(t))
			},
			kept:         true,
			wantRequests: []string{read, tombstone, softDelete},
			wantErrors: []string{
				"Cannot delete the experiment", "Permission denied",
				`The experiment is still active. Its name is now "probe-experiment-deleted-23"`,
			},
		},
		{
			// The delete arrived and its answer did not: the server is
			// asked before anything is said about the experiment.
			name:  "the answer to the delete is lost, and the experiment is deleted: destroyed",
			state: probeState(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t), asTombstone("deleted")).on(renameRoute, empty(t)).on(deleteRoute, badGateway)
			},
			wantRequests: []string{read, tombstone, softDelete, read},
		},
		{
			name:  "the answer to the delete is lost, and the experiment is gone: destroyed",
			state: probeState(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t), notFound(t)).on(renameRoute, empty(t)).on(deleteRoute, badGateway)
			},
			wantRequests: []string{read, tombstone, softDelete, read},
		},
		{
			name:  "the answer to the delete is lost, and the experiment is active: the delete did not arrive",
			state: probeState(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t), asTombstone("active")).on(renameRoute, empty(t)).on(deleteRoute, badGateway)
			},
			kept:         true,
			wantRequests: []string{read, tombstone, softDelete, read},
			wantErrors: []string{
				"Cannot delete the experiment", "HTTP 502",
				`The experiment is still active. Its name is now "probe-experiment-deleted-23"`,
			},
		},
		{
			name:  "the answer to the delete is lost, and so is the one to the read: nothing is said that is not known",
			state: probeState(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(getRoute, active(t), badGateway).on(renameRoute, empty(t)).on(deleteRoute, badGateway)
			},
			kept:         true,
			wantRequests: []string{read, tombstone, softDelete, read},
			wantErrors: []string{
				"Cannot delete the experiment", "the server may have applied the request all the same",
				"Whether the experiment is deleted is not known, because reading it failed too",
				`Its name is now "probe-experiment-deleted-23"`,
			},
			wantAbsent: []string{"The experiment is still active."},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			tc.script(t, server)
			var settings map[string]any
			if tc.workspaces {
				settings = map[string]any{"workspace": "elsewhere"}
			}
			state, diagnostics := server.configured(settings).destroy(experimentType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if got, want := hasError(diagnostics), len(tc.wantErrors) > 0; got != want {
				t.Errorf("the destroy ended with an error: %t, want %t", got, want)
			}
			if (state != nil) != tc.kept {
				t.Errorf("the experiment is in the state after the destroy: %t, want %t", state != nil, tc.kept)
			}
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestExperimentImport(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		id         string
		wantState  attributes
		wantError  string
	}{
		{name: "an id", id: "23", wantState: attributes{"id": "23", "force_destroy": false}},
		{name: "an id on a server with workspaces", workspaces: true, id: "23", wantState: attributes{"id": "23", "force_destroy": false}},
		{
			name: "a workspace and an id", workspaces: true, id: "team-a/23",
			wantState: attributes{"id": "23", "workspace": "team-a", "force_destroy": false},
		},
		{
			name: "a workspace on a server without workspaces", id: "team-a/23",
			wantError: `The import ID "team-a/23" names the workspace "team-a", and the MLflow server at`,
		},
		{name: "nothing", id: "", wantError: `Expected the id of the experiment, such as 12`},
		{name: "a workspace and no id", id: "team-a/", wantError: `got "team-a/"`},
		{name: "an id and no workspace", id: "/23", wantError: `got "/23"`},
		{name: "one part too many", workspaces: true, id: "a/b/23", wantError: `got "a/b/23"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			state, diagnostics := server.configured(nil).importing(experimentType, tc.id)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, tc.wantError)
				return
			}
			wantDiagnostics(t, diagnostics)
			want := attributes{
				"id": nil, "name": nil, "artifact_location": nil, "tags": nil, "force_destroy": nil,
				"workspace": nil, "lifecycle_stage": nil, "creation_time": nil,
			}
			maps.Copy(want, tc.wantState)
			wantState(t, state, want)
			// The experiment itself is read by the refresh that follows.
			wantRequests(t, server)
		})
	}
}

// What the plan settles: the stage, which is always "active"; the
// workspace, which on a server with workspaces is known before the apply;
// and what a server refuses.
func TestExperimentPlan(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		// provider is the workspace of the provider block.
		provider string
		state    attributes
		config   attributes
		// missing is a workspace the server does not have.
		missing bool
		// want are the planned values the case is about.
		want         attributes
		wantReplaces []string
		// wantRequests is what the plan asks beyond what the server is.
		wantRequests []string
		wantError    string
	}{
		{
			name:   "a create without workspaces: the server will say what the workspace is called",
			config: attributes{"name": probeName},
			want: attributes{
				"id": unknown{}, "workspace": unknown{}, "artifact_location": unknown{}, "creation_time": unknown{},
				"lifecycle_stage": "active", "force_destroy": false, "tags": nil,
			},
		},
		{
			name: "a create with workspaces and none named anywhere: the default workspace", workspaces: true,
			config: attributes{"name": probeName},
			want:   attributes{"workspace": "default", "lifecycle_stage": "active"},
		},
		{
			name: "a create in the provider's workspace", workspaces: true, provider: "team-a",
			config: attributes{"name": probeName},
			want:   attributes{"workspace": "team-a"},
		},
		{
			name: "a create in the resource's workspace", workspaces: true, provider: "team-a",
			config: attributes{"name": probeName, "workspace": "team-b"},
			want:   attributes{"workspace": "team-b"},
		},
		{
			name:   "nothing to do",
			state:  probeState(nil),
			config: attributes{"name": probeName, "tags": map[string]string{"empty": "", "team": "a"}},
			want:   probeState(nil),
		},
		{
			// Whatever refers to the experiment keeps a known value.
			name:   "a new name and other tags: an update in place, and what the server chose stays known",
			state:  probeState(nil),
			config: attributes{"name": "renamed", "tags": map[string]string{"team": "b"}},
			want:   probeState(attributes{"name": "renamed", "tags": map[string]string{"team": "b"}}),
		},
		{
			name:   "deleted on the server: planned to be active again, in place",
			state:  probeState(attributes{"lifecycle_stage": "deleted"}),
			config: attributes{"name": probeName, "tags": map[string]string{"empty": "", "team": "a"}},
			want:   probeState(nil),
		},
		{
			name:   "the location leaves the configuration: it stays, and nothing is replaced",
			state:  probeState(nil),
			config: attributes{"name": probeName, "tags": map[string]string{"empty": "", "team": "a"}},
			want:   attributes{"artifact_location": probeLocation},
		},
		{
			name:         "another location: a replacement",
			state:        probeState(nil),
			config:       attributes{"name": probeName, "artifact_location": "s3://probe-bucket/other"},
			want:         attributes{"artifact_location": "s3://probe-bucket/other"},
			wantReplaces: []string{`AttributeName("artifact_location")`},
		},
		{
			name: "the experiment is where the provider works: nothing to do, and nothing to ask", workspaces: true,
			provider: "team-a",
			state:    probeState(attributes{"workspace": "team-a"}),
			config:   attributes{"name": probeName, "tags": map[string]string{"empty": "", "team": "a"}},
			want:     probeState(attributes{"workspace": "team-a"}),
		},
		{
			// As a create leaves it whose read back failed.
			name: "the state does not know the workspace: planned where the provider works, in place", workspaces: true,
			provider: "team-a",
			state:    probeState(attributes{"workspace": nil}),
			config:   attributes{"name": probeName, "tags": map[string]string{"empty": "", "team": "a"}},
			want:     attributes{"workspace": "team-a"},
		},
		{
			name: "the provider was pointed at another workspace: a replacement, not a search over there", workspaces: true,
			provider:     "team-b",
			state:        probeState(attributes{"workspace": "team-a"}),
			config:       attributes{"name": probeName},
			want:         attributes{"workspace": "team-b"},
			wantReplaces: []string{`AttributeName("workspace")`},
			// Whether the server has the workspace the experiment would
			// be created in, before the plan says that it is destroyed.
			wantRequests: []string{"/version [in team-b]"},
		},
		{
			// A misspelt workspace of the provider would replace every
			// experiment that names none: destroy it, and create nothing.
			name: "the provider was pointed at a workspace the server does not have: no plan", workspaces: true,
			provider:     "team-a",
			missing:      true,
			state:        probeState(attributes{"workspace": "probe-ws"}),
			config:       attributes{"name": probeName},
			wantRequests: []string{"/version [in team-a]"},
			wantError:    `The provider is configured for the workspace "team-a", which the MLflow server at`,
		},
		{
			// Created there, the experiment is lost to nobody; and the
			// workspace may be one that the same apply creates.
			name: "a create in a workspace of the provider that the server does not have: not asked", workspaces: true,
			provider: "team-a",
			missing:  true,
			config:   attributes{"name": probeName},
			want:     attributes{"workspace": "team-a"},
		},
		{
			name: "the provider's workspace was removed: back to the default one, a replacement", workspaces: true,
			state:        probeState(attributes{"workspace": "team-a"}),
			config:       attributes{"name": probeName},
			want:         attributes{"workspace": "default"},
			wantReplaces: []string{`AttributeName("workspace")`},
			// The replacement follows from the provider's workspace alone, so
			// the plan asks whether the server has that one.
			wantRequests: []string{defaultWorkspaceAsked},
		},
		{
			name: "the resource names the workspace of the state: the provider's does not matter", workspaces: true,
			provider: "team-b",
			state:    probeState(attributes{"workspace": "team-a"}),
			config:   attributes{"name": probeName, "workspace": "team-a", "tags": map[string]string{"empty": "", "team": "a"}},
			want:     attributes{"workspace": "team-a"},
		},
		{
			// Not asked for: it may be a workspace that this apply creates.
			name: "the resource names another workspace: a replacement", workspaces: true,
			missing:      true,
			state:        probeState(attributes{"workspace": "team-a"}),
			config:       attributes{"name": probeName, "workspace": "team-b"},
			want:         attributes{"workspace": "team-b"},
			wantReplaces: []string{`AttributeName("workspace")`},
		},
		{
			name:      "a workspace for a server without workspaces",
			config:    attributes{"name": probeName, "workspace": "team-a"},
			wantError: `workspace is set to "team-a", and the MLflow server at`,
		},
		{
			// What such a server reports and the state holds, and so what
			// `terraform plan -generate-config-out` writes.
			name:   "the workspace of the state, named for a server without workspaces: nothing to do",
			state:  probeState(nil),
			config: attributes{"name": probeName, "workspace": "default", "tags": map[string]string{"empty": "", "team": "a"}},
			want:   probeState(nil),
		},
		{
			name:   "a create with the default workspace named for a server without workspaces",
			config: attributes{"name": probeName, "workspace": "default"},
			want:   attributes{"workspace": "default"},
		},
		{
			name: "a location for a server with workspaces", workspaces: true,
			config:    attributes{"name": probeName, "artifact_location": probeLocation},
			wantError: "It then stores the artifacts of every experiment under the artifact root of its workspace",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			if tc.missing {
				server.on(versionRoute, answer{status: http.StatusNotFound, body: recorded(t, "workspace-not-found.json")})
			}
			var settings map[string]any
			if tc.provider != "" {
				settings = map[string]any{"workspace": tc.provider}
			}
			plan, diagnostics := server.configured(settings).plan(experimentType, tc.state, tc.config)
			// A plan asks what the server is, and nothing of the experiment.
			wantRequests(t, server, tc.wantRequests...)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, tc.wantError)
				return
			}
			wantDiagnostics(t, diagnostics)
			for name, want := range tc.want {
				if got := plan.state[name]; fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", want) {
					t.Errorf("planned %s = %#v, want %#v", name, got, want)
				}
			}
			if !slices.Equal(plan.replaces, tc.wantReplaces) {
				t.Errorf("the plan replaces because of %v, want %v", plan.replaces, tc.wantReplaces)
			}
		})
	}
}

// The plan of a destroy has nothing to settle, and asks nothing: not even
// what the server is, which may be gone by then.
func TestExperimentPlanOfADestroy(t *testing.T) {
	server := &scripted{t: t, workspaces: true, version: "3.13.0"}
	mlflow := server.configured(map[string]any{"workspace": "elsewhere"})
	plan, diagnostics := mlflow.plan(experimentType, probeState(attributes{"workspace": "probe-ws"}), nil)
	wantDiagnostics(t, diagnostics)
	if plan.state != nil || len(plan.replaces) > 0 {
		t.Errorf("the plan of a destroy is %s, replacing because of %v; want no object", plan.state, plan.replaces)
	}
	wantRequests(t, server)
}

// A server that does not answer may be one that the apply itself starts. An
// experiment that is yet to be created is planned without it, with a
// warning, and with the workspace left open; Terraform plans it again
// during the apply. An experiment that is in the state has a server.
func TestExperimentPlanWithoutAnAnswer(t *testing.T) {
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(busy.Close)
	const warning = "The MLflow server does not answer yet"
	tests := []struct {
		name    string
		address string
		state   attributes
		want    attributes
		// wantText is in the diagnostics, and wantError says of what kind
		// they are.
		wantText  string
		wantError bool
	}{
		{
			name: "nothing listens, and the experiment is new: planned, with a warning", address: "http://127.0.0.1:1",
			want: attributes{
				"name": probeName, "workspace": unknown{}, "id": unknown{}, "lifecycle_stage": "active", "force_destroy": false,
			},
			wantText: warning + ": GET /version: no answer from the MLflow server",
		},
		{
			name: "a proxy answers for a server that is not up, and the experiment is new", address: busy.URL,
			want:     attributes{"name": probeName, "workspace": unknown{}},
			wantText: warning + ": GET /version: HTTP 503",
		},
		{
			name: "nothing listens, and the experiment is in the state: no plan", address: "http://127.0.0.1:1",
			state:    probeState(nil),
			wantText: "Cannot identify the MLflow server: GET /version: no answer from the MLflow server", wantError: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearEnvironment(t)
			mlflow := newProtocol(t)
			settings := map[string]any{"tracking_uri": tc.address, "max_retries": int64(0)}
			if diagnostics := mlflow.configure(settings); len(diagnostics) > 0 {
				t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
			}
			plan, diagnostics := mlflow.plan(experimentType, tc.state, attributes{"name": probeName})
			wantDiagnostics(t, diagnostics, tc.wantText)
			if got := hasError(diagnostics); got != tc.wantError {
				t.Errorf("the plan ended with an error: %t, want %t: %s", got, tc.wantError, texts(diagnostics))
			}
			for name, want := range tc.want {
				if got := plan.state[name]; fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", want) {
					t.Errorf("planned %s = %#v, want %#v", name, got, want)
				}
			}
		})
	}
}

// A provider block whose values are not known yet has no client. The plan
// of an experiment must not fail on that: the apply has one.
func TestExperimentPlanWithoutAClient(t *testing.T) {
	clearEnvironment(t)
	mlflow := newProtocol(t)
	if diagnostics := mlflow.configure(map[string]any{"tracking_uri": unknown{}}); len(diagnostics) > 0 {
		t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
	}
	plan, diagnostics := mlflow.plan(experimentType, nil, attributes{"name": probeName})
	wantDiagnostics(t, diagnostics)
	for name, want := range (attributes{"name": probeName, "workspace": unknown{}, "lifecycle_stage": "active"}) {
		if got := plan.state[name]; fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", want) {
			t.Errorf("planned %s = %#v, want %#v", name, got, want)
		}
	}
}

// Every operation asks first what the server is, and stops there.
func TestExperimentStopsAtAServerItCannotUse(t *testing.T) {
	const tooOld = "runs MLflow 3.13.0, which is older than 3.14.0"
	operations := map[string]func(mlflow *protocol) []*tfprotov6.Diagnostic{
		"plan": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.plan(experimentType, nil, attributes{"name": probeName})
			return diagnostics
		},
		"read": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.refresh(experimentType, probeState(nil))
			return diagnostics
		},
		"destroy": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.destroy(experimentType, probeState(nil))
			return diagnostics
		},
		"import with a workspace": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.importing(experimentType, "team-a/23")
			return diagnostics
		},
		"data source": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.data(experimentType, attributes{"name": probeName})
			return diagnostics
		},
	}
	for name, operation := range operations {
		t.Run(name, func(t *testing.T) {
			server := &scripted{t: t, version: "3.13.0"}
			wantDiagnostics(t, operation(server.configured(nil)), "Cannot identify the MLflow server", tooOld)
			wantRequests(t, server)
		})
	}
}

func TestExperimentDataSourceRead(t *testing.T) {
	found := attributes{
		"id": probeID, "name": probeName, "workspace": "default", "artifact_location": probeLocation,
		"lifecycle_stage": "active", "creation_time": probeCreated, "last_update_time": probeCreated,
		"tags": map[string]string{"empty": "", "team": "a"},
	}
	tests := []struct {
		name       string
		workspaces bool
		// provider is the workspace of the provider block.
		provider    string
		config      attributes
		route       string
		answer      func(t *testing.T) answer
		wantState   attributes
		wantRequest string
		wantErrors  []string
		wantAbsent  []string
	}{
		{
			name: "by name", config: attributes{"name": probeName}, route: getByNameRoute,
			answer:      func(t *testing.T) answer { return ok(recorded(t, "experiment-get.json")) },
			wantState:   found,
			wantRequest: "experiments/get-by-name?experiment_name=probe-experiment",
		},
		{
			name: "by id, which the server spells its own way", config: attributes{"id": "023"}, route: getRoute,
			answer:      func(t *testing.T) answer { return ok(recorded(t, "experiment-get.json")) },
			wantState:   found,
			wantRequest: "experiments/get?experiment_id=023",
		},
		{
			name: "every tag, those of MLflow's namespace too", config: attributes{"id": probeID}, route: getRoute,
			answer: func(*testing.T) answer {
				return ok(experimentBody(probeName, "active", probeCreated, map[string]string{
					"team": "a", "mlflow.note.content": "written in the UI",
				}))
			},
			wantState: func() attributes {
				with := maps.Clone(found)
				with["tags"] = map[string]string{"team": "a", "mlflow.note.content": "written in the UI"}
				return with
			}(),
			wantRequest: "experiments/get?experiment_id=23",
		},
		{
			name: "deleted, and other times of creation and of the last change", config: attributes{"name": "probe-plain"},
			route:  getByNameRoute,
			answer: func(t *testing.T) answer { return ok(recorded(t, "experiment-get-deleted.json")) },
			wantState: attributes{
				"id": "24", "name": "probe-plain", "workspace": "default", "artifact_location": "mlflow-artifacts:/24",
				"lifecycle_stage": "deleted", "creation_time": int64(1797019493131), "last_update_time": int64(1797019493363),
				"tags": map[string]string{},
			},
			wantRequest: "experiments/get-by-name?experiment_name=probe-plain",
		},
		{
			name: "in a workspace", workspaces: true, config: attributes{"name": probeName, "workspace": "probe-ws"},
			route:  getByNameRoute,
			answer: func(t *testing.T) answer { return ok(recorded(t, "experiment-get-workspace.json")) },
			wantState: attributes{
				"id": "17", "name": probeName, "workspace": "probe-ws",
				"artifact_location": "mlflow-artifacts:/workspaces/probe-ws/17", "lifecycle_stage": "active",
				"creation_time": int64(1797019493572), "last_update_time": int64(1797019493572), "tags": map[string]string{},
			},
			wantRequest: "experiments/get-by-name?experiment_name=probe-experiment [in probe-ws]",
		},
		{
			name: "no experiment of that name", config: attributes{"name": "probe-nobody"}, route: getByNameRoute,
			answer: func(t *testing.T) answer {
				return answer{status: 404, body: recorded(t, "experiment-get-by-name-not-found.json")}
			},
			wantRequest: "experiments/get-by-name?experiment_name=probe-nobody",
			wantErrors:  []string{"No such experiment", `has no experiment named "probe-nobody".`},
		},
		{
			name: "no experiment with that id, in a workspace", workspaces: true,
			config: attributes{"id": "987654", "workspace": "probe-ws"}, route: getRoute,
			answer:      notFound,
			wantRequest: "experiments/get?experiment_id=987654 [in probe-ws]",
			wantErrors:  []string{"No such experiment", `has no experiment with the id "987654" in the workspace "probe-ws".`},
		},
		{
			name: "a workspace the server does not have", workspaces: true,
			config: attributes{"name": probeName, "workspace": "team-a"}, route: getByNameRoute,
			answer: func(t *testing.T) answer {
				return answer{status: 404, body: recorded(t, "workspace-not-found.json")}
			},
			wantRequest: "experiments/get-by-name?experiment_name=probe-experiment [in team-a]",
			wantErrors: []string{
				"Cannot read the experiment", `the workspace "team-a", which the server does not have`,
				"The workspace is the one the workspace attribute of this data source names.",
			},
			// A data source is in no state.
			wantAbsent: []string{stateHint, "terraform state rm"},
		},
		{
			name: "a workspace of the provider that the server does not have", workspaces: true, provider: "team-a",
			config: attributes{"id": probeID}, route: getRoute,
			answer: func(t *testing.T) answer {
				return answer{status: 404, body: recorded(t, "workspace-not-found.json")}
			},
			wantRequest: "experiments/get?experiment_id=23 [in team-a]",
			wantErrors: []string{
				"Cannot read the experiment", `the workspace "team-a", which the server does not have`,
				"The workspace is the one of the provider configuration: its workspace attribute, or the MLFLOW_WORKSPACE",
			},
			wantAbsent: []string{stateHint, "terraform state rm"},
		},
		{
			name:       "a workspace for a server without workspaces",
			config:     attributes{"name": probeName, "workspace": "team-a"},
			route:      getByNameRoute,
			answer:     func(t *testing.T) answer { return ok(recorded(t, "experiment-get.json")) },
			wantErrors: []string{"The server runs without workspaces", `workspace is set to "team-a"`},
		},
		{
			// What workspace = mlflow_experiment.<name>.workspace is on
			// such a server.
			name:        "the default workspace named for a server without workspaces",
			config:      attributes{"name": probeName, "workspace": "default"},
			route:       getByNameRoute,
			answer:      func(t *testing.T) answer { return ok(recorded(t, "experiment-get.json")) },
			wantRequest: "experiments/get-by-name?experiment_name=probe-experiment",
			wantState:   found,
		},
		{
			name: "a refusal", config: attributes{"id": probeID}, route: getRoute, answer: forbidden,
			wantRequest: "experiments/get?experiment_id=23",
			wantErrors:  []string{"Cannot read the experiment", "Permission denied"},
		},
		{
			name: "a 404 page is not a missing experiment", config: attributes{"id": probeID}, route: getRoute,
			answer: func(t *testing.T) answer {
				return answer{status: 404, body: recorded(t, "missing-route.html")}
			},
			wantRequest: "experiments/get?experiment_id=23",
			wantErrors:  []string{"Cannot read the experiment", "HTTP 404, and the body is not an MLflow error"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := (&scripted{t: t, workspaces: tc.workspaces}).on(tc.route, tc.answer(t))
			var settings map[string]any
			if tc.provider != "" {
				settings = map[string]any{"workspace": tc.provider}
			}
			state, diagnostics := server.configured(settings).data(experimentType, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if len(tc.wantErrors) == 0 {
				wantState(t, state, tc.wantState)
			}
			if tc.wantRequest == "" {
				wantRequests(t, server)
			} else {
				wantRequests(t, server, tc.wantRequest)
			}
		})
	}
}
