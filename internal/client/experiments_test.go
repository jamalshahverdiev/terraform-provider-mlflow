package client

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// apiCall is one method of the client as the tests of this file and its
// neighbours exercise it: what it has to send, and how to make it send it.
type apiCall struct {
	name string
	// route is "METHOD /path", the key of the fake server's table.
	route string
	// invoke makes the call and returns only its error.
	invoke func(ctx context.Context, c *Client) error
	// wantBody is the JSON the call has to send, and wantQuery its query.
	wantBody  string
	wantQuery string
	// success is a body the server answers the call with when all is well.
	success string
	// repeated says that the call is sent again after MLflow's own 503.
	repeated bool
	// bare says that the call belongs to no workspace.
	bare bool
	// reads says that the call changes nothing although it is a POST, and
	// is treated as a GET is.
	reads bool
}

func experimentCalls(t *testing.T) []apiCall {
	t.Helper()
	const experiments = " /api/2.0/mlflow/experiments/"
	empty, found := testdata(t, "empty.json"), testdata(t, "experiment-get.json")
	return []apiCall{
		{
			name: "CreateExperiment", route: "POST" + experiments + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateExperiment(ctx, "probe-experiment", "s3://probe-bucket/experiments",
					map[string]string{"team": "a", "empty": ""})
				return err
			},
			// The tags in the order of their keys, whatever order the map
			// gave them in.
			wantBody: `{"name":"probe-experiment","artifact_location":"s3://probe-bucket/experiments",` +
				`"tags":[{"key":"empty","value":""},{"key":"team","value":"a"}]}`,
			success: testdata(t, "experiment-create.json"),
		},
		{
			name: "GetExperiment", route: "GET" + experiments + "get",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.GetExperiment(ctx, "23")
				return err
			},
			wantQuery: "experiment_id=23", success: found, repeated: true,
		},
		{
			name: "GetExperimentByName", route: "GET" + experiments + "get-by-name",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.GetExperimentByName(ctx, "a name/with: what & a URL escapes?")
				return err
			},
			wantQuery: "experiment_name=a+name%2Fwith%3A+what+%26+a+URL+escapes%3F", success: found, repeated: true,
		},
		{
			name: "RenameExperiment", route: "POST" + experiments + "update",
			invoke: func(ctx context.Context, c *Client) error {
				return c.RenameExperiment(ctx, "23", "probe-renamed")
			},
			wantBody: `{"experiment_id":"23","new_name":"probe-renamed"}`, success: empty, repeated: true,
		},
		{
			name: "DeleteExperiment", route: "POST" + experiments + "delete",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteExperiment(ctx, "23")
			},
			wantBody: `{"experiment_id":"23"}`, success: empty, repeated: true,
		},
		{
			name: "RestoreExperiment", route: "POST" + experiments + "restore",
			invoke: func(ctx context.Context, c *Client) error {
				return c.RestoreExperiment(ctx, "23")
			},
			wantBody: `{"experiment_id":"23"}`, success: empty,
		},
		{
			name: "SetExperimentTag", route: "POST" + experiments + "set-experiment-tag",
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetExperimentTag(ctx, "23", "team", "")
			},
			// An empty value is a value, and is sent.
			wantBody: `{"experiment_id":"23","key":"team","value":""}`, success: empty, repeated: true,
		},
		{
			name: "DeleteExperimentTag", route: "POST" + experiments + "delete-experiment-tag",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteExperimentTag(ctx, "23", "team")
			},
			wantBody: `{"experiment_id":"23","key":"team"}`, success: empty, repeated: true,
		},
		{
			// Every experiment of the workspace, the deleted ones too. It
			// is a POST and changes nothing.
			name: "SearchExperiments", route: "POST" + experiments + "search",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.SearchExperiments(ctx)
				return err
			},
			wantBody: `{"max_results":1000,"view_type":"ALL"}`, success: testdata(t, "experiments-search-last.json"),
			repeated: true, reads: true,
		},
	}
}

// checkRequests runs every call against a server that answers it with a
// success, and compares what arrived with what MLflow expects: the method
// and the path, the query or the JSON body, and the workspace header on
// the calls that belong to a workspace and on no other.
func checkRequests(t *testing.T, calls []apiCall) {
	t.Helper()
	for _, call := range calls {
		for _, workspace := range []string{"", "team-a"} {
			t.Run(fmt.Sprintf("%s in the workspace %q", call.name, workspace), func(t *testing.T) {
				t.Parallel()
				routes := authServer(t)
				routes["GET /api/3.0/mlflow/server-info"] = reply{
					status: http.StatusOK, body: `{"store_type":"SqlStore","workspaces_enabled":true}`,
				}
				status := http.StatusOK
				if call.success == "" {
					status = http.StatusNoContent
				}
				routes[call.route] = reply{status: status, body: call.success}
				server := newFake(t, routes)
				c, _ := newTestClient(t, server.URL)

				if err := call.invoke(t.Context(), c.InWorkspace(workspace)); err != nil {
					t.Fatalf("%s() = %v", call.name, err)
				}
				requests := server.seenRequests()
				sent := requests[len(requests)-1]
				if got := sent.method + " " + sent.path; got != call.route {
					t.Errorf("request = %s, want %s", got, call.route)
				}
				if sent.query != call.wantQuery {
					t.Errorf("query = %q, want %q", sent.query, call.wantQuery)
				}
				if sent.body != call.wantBody {
					t.Errorf("body = %s\nwant   %s", sent.body, call.wantBody)
				}
				wantContentType := ""
				if call.wantBody != "" {
					wantContentType = "application/json"
				}
				if got := sent.header.Get("Content-Type"); got != wantContentType {
					t.Errorf("Content-Type = %q, want %q", got, wantContentType)
				}
				wantWorkspace := workspace
				if call.bare {
					wantWorkspace = ""
				}
				if got := sent.header.Get(workspaceHeader); got != wantWorkspace {
					t.Errorf("%s = %q, want %q", workspaceHeader, got, wantWorkspace)
				}
			})
		}
	}
}

// failure is an answer a real server gives to more than one call, and the
// one class of error the call has to return for it.
type failure struct {
	name   string
	answer reply
	is     func(error) bool
	isNot  func(error) bool
	// inWorkspace sends the call to this workspace.
	inWorkspace string
	// once says that the answer is final for every call.
	once bool
}

func failures(t *testing.T) []failure {
	t.Helper()
	return []failure{
		{
			name:   "the object does not exist",
			answer: reply{status: http.StatusNotFound, body: testdata(t, "not-found.json")},
			is:     IsNotFound, isNot: IsWorkspaceMissing, once: true,
		},
		{
			name:   "the name is taken",
			answer: reply{status: http.StatusBadRequest, body: testdata(t, "already-exists.json")},
			is:     IsAlreadyExists, once: true,
		},
		{
			name:   "the database refused the value",
			answer: reply{status: http.StatusBadRequest, body: testdata(t, "experiment-rename-taken.json")},
			is:     IsBadRequest, isNot: IsAlreadyExists, once: true,
		},
		{
			// A 500 that says for certain what is wrong: never sent twice.
			name:   "the experiment is deleted",
			answer: reply{status: http.StatusInternalServerError, body: testdata(t, "experiment-rename-deleted.json")},
			is:     IsInvalidState, isNot: IsAmbiguousWrite, once: true,
		},
		{
			// A 501 that is a refusal: the gateway of the server is switched
			// off, and stays so however often it is asked.
			name:   "the server does not serve the route as it is started",
			answer: reply{status: http.StatusNotImplemented, body: testdata(t, "gateway-disabled.json")},
			is:     IsNotImplemented, isNot: IsNotFound, once: true,
		},
		{
			name:   "the auth app refuses the user, in plain text",
			answer: reply{status: http.StatusForbidden, body: testdata(t, "forbidden.txt")},
			is:     IsPermissionDenied, isNot: IsNotFound, once: true,
		},
		{
			name:   "the auth app wants credentials, in plain text",
			answer: reply{status: http.StatusUnauthorized, body: testdata(t, "unauthenticated.txt")},
			is:     IsUnauthenticated, once: true,
		},
		{
			// Not "the object is gone": the 404 page of the web framework.
			name:   "the route does not exist",
			answer: reply{status: http.StatusNotFound, body: testdata(t, "missing-route.html")},
			is:     IsRouteMissing, isNot: IsNotFound, once: true,
		},
		{
			// Not "the object is gone" either: it was looked for in a
			// workspace the server does not have.
			name:   "the workspace of the request does not exist",
			answer: reply{status: http.StatusNotFound, body: testdata(t, "workspace-not-found.json")},
			is:     IsWorkspaceMissing, isNot: IsNotFound, inWorkspace: "team-a", once: true,
		},
		{
			name:   "MLflow is temporarily unavailable",
			answer: reply{status: http.StatusServiceUnavailable, body: testdata(t, "temporarily-unavailable.json")},
			is:     isUnavailable,
		},
	}
}

func isUnavailable(err error) bool {
	return hasCode(err, codeTemporarilyUnavailable)
}

// checkFailures answers every call with every failure and looks at two
// things: the class of the error, and how often the call was sent. A call
// that is safe to repeat is sent again after MLflow's own 503 and after
// nothing else; a call that is not is sent once, whatever the answer.
func checkFailures(t *testing.T, calls []apiCall) {
	t.Helper()
	for _, call := range calls {
		for _, failed := range failures(t) {
			if call.bare && failed.inWorkspace != "" {
				// A call that belongs to no workspace is not answered
				// about the workspace of the request.
				continue
			}
			t.Run(call.name+": "+failed.name, func(t *testing.T) {
				t.Parallel()
				routes := authServer(t)
				routes["GET /api/3.0/mlflow/server-info"] = reply{
					status: http.StatusOK, body: `{"store_type":"SqlStore","workspaces_enabled":true}`,
				}
				routes[call.route] = failed.answer
				server := newFake(t, routes)
				c, _ := newTestClient(t, server.URL)

				err := call.invoke(t.Context(), c.InWorkspace(failed.inWorkspace))
				if err == nil || !failed.is(err) {
					t.Fatalf("%s() = %v, not the expected class of error", call.name, err)
				}
				if failed.isNot != nil && failed.isNot(err) {
					t.Errorf("%s() = %v, which must not be taken for the other class", call.name, err)
				}
				if strings.Contains(err.Error(), "[SQL") || strings.Contains(err.Error(), "parameters") {
					t.Errorf("the error carries the statement of the database: %v", err)
				}
				method, path, _ := strings.Cut(call.route, " ")
				want := 1
				if !failed.once && call.repeated {
					want = 1 + DefaultMaxRetries
				}
				if got := server.count(method, path); got != want {
					t.Errorf("the call was sent %d times, want %d", got, want)
				}
				write := method != http.MethodGet && !call.reads
				if ambiguous := IsAmbiguousWrite(err); ambiguous != (!failed.once && write) {
					t.Errorf("IsAmbiguousWrite = %t for %s answered with %d", ambiguous, method, failed.answer.status)
				}
				if said := strings.Contains(err.Error(), "may have applied"); said != (!failed.once && write) {
					t.Errorf("the error says that the request may have been applied: %t; %v", said, err)
				}
			})
		}
	}
}

func TestExperimentRequests(t *testing.T) {
	t.Parallel()
	checkRequests(t, experimentCalls(t))
}

func TestExperimentFailures(t *testing.T) {
	t.Parallel()
	checkFailures(t, experimentCalls(t))
}

func TestCreateExperiment(t *testing.T) {
	t.Parallel()
	const route = "POST /api/2.0/mlflow/experiments/create"
	tests := []struct {
		name     string
		location string
		tags     map[string]string
		answer   reply
		wantBody string
		wantID   string
		wantErr  string // empty: success
	}{
		{
			name:     "only a name: the optional fields are left out, not sent empty",
			answer:   reply{status: 200, body: testdata(t, "experiment-create.json")},
			wantBody: `{"name":"probe-experiment"}`, wantID: "23",
		},
		{
			name: "tags without a location", tags: map[string]string{"b": "2", "a": "1"},
			answer:   reply{status: 200, body: testdata(t, "experiment-create.json")},
			wantBody: `{"name":"probe-experiment","tags":[{"key":"a","value":"1"},{"key":"b","value":"2"}]}`, wantID: "23",
		},
		{
			name: "a location on a server with workspaces", location: "s3://probe-bucket/experiments",
			answer:   reply{status: 400, body: testdata(t, "experiment-artifact-location-with-workspaces.json")},
			wantBody: `{"name":"probe-experiment","artifact_location":"s3://probe-bucket/experiments"}`,
			wantErr: "POST /api/2.0/mlflow/experiments/create: HTTP 400 INVALID_PARAMETER_VALUE: artifact_location " +
				"cannot be specified when workspaces are enabled",
		},
		{
			name:     "the name is taken, on PostgreSQL",
			answer:   reply{status: 400, body: testdata(t, "experiment-already-exists-postgres.json")},
			wantBody: `{"name":"probe-experiment"}`,
			wantErr:  `duplicate key value violates unique constraint "uq_experiments_workspace_name"`,
		},
		{
			name:     "an answer without an id",
			answer:   reply{status: 200, body: "{}"},
			wantBody: `{"name":"probe-experiment"}`,
			wantErr:  `POST /api/2.0/mlflow/experiments/create: the answer has no "experiment_id"`,
		},
		{
			name:     "an answer that is not JSON",
			answer:   reply{status: 200, body: "<html><title>Sign in</title></html>"},
			wantBody: `{"name":"probe-experiment"}`,
			wantErr:  "the answer is not the JSON MLflow sends",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes[route] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			id, err := c.CreateExperiment(t.Context(), "probe-experiment", tc.location, tc.tags)
			switch {
			case tc.wantErr == "" && (err != nil || id != tc.wantID):
				t.Errorf("CreateExperiment() = %q, %v; want %q", id, err, tc.wantID)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("CreateExperiment() = %q, %v; want an error with %q", id, err, tc.wantErr)
			case tc.wantErr != "" && id != "":
				t.Errorf("CreateExperiment() returns the id %q with an error", id)
			case tc.wantErr != "" && IsAmbiguousWrite(err) != (tc.answer.status == http.StatusOK):
				t.Errorf("IsAmbiguousWrite(%v) = %t", err, IsAmbiguousWrite(err))
			}
			requests := server.seenRequests()
			if sent := requests[len(requests)-1]; sent.body != tc.wantBody {
				t.Errorf("body = %s\nwant   %s", sent.body, tc.wantBody)
			}
		})
	}
}

// A create whose answer is lost, or does not say whether the experiment was
// made, is never sent a second time: the second one would be told that the
// name is taken, by the experiment the first one made.
func TestCreateExperimentIsNeverSentTwice(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes["POST /api/2.0/mlflow/experiments/create"] = reply{
				status: status, body: testdata(t, "temporarily-unavailable.json"),
			}
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			_, err := c.CreateExperiment(t.Context(), "probe-experiment", "", nil)
			if !IsAmbiguousWrite(err) {
				t.Errorf("CreateExperiment() = %v, want an error that IsAmbiguousWrite", err)
			}
			if got := server.count(http.MethodPost, "/api/2.0/mlflow/experiments/create"); got != 1 {
				t.Errorf("the create was sent %d times, want once", got)
			}
		})
	}
}

func TestGetExperiment(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		answer  reply
		want    Experiment
		wantErr string // empty: success
	}{
		{
			name:   "with tags, one of them empty",
			answer: reply{status: 200, body: testdata(t, "experiment-get.json")},
			want: Experiment{
				ID: "23", Name: "probe-experiment", ArtifactLocation: "s3://probe-bucket/experiments",
				LifecycleStage: StageActive, CreationTime: 1797019493085, LastUpdateTime: 1797019493085,
				Tags: map[string]string{"empty": "", "team": "a"}, Workspace: DefaultWorkspace,
			},
		},
		{
			name:   "without tags: the key is absent, and the map is empty",
			answer: reply{status: 200, body: testdata(t, "experiment-get-no-tags.json")},
			want: Experiment{
				ID: "24", Name: "probe-plain", ArtifactLocation: "mlflow-artifacts:/24",
				LifecycleStage: StageActive, CreationTime: 1797019493131, LastUpdateTime: 1797019493131,
				Tags: map[string]string{}, Workspace: DefaultWorkspace,
			},
		},
		{
			name:   "deleted: returned with its stage, not as an error",
			answer: reply{status: 200, body: testdata(t, "experiment-get-deleted.json")},
			want: Experiment{
				ID: "24", Name: "probe-plain", ArtifactLocation: "mlflow-artifacts:/24",
				LifecycleStage: StageDeleted, CreationTime: 1797019493131, LastUpdateTime: 1797019493363,
				Tags: map[string]string{}, Workspace: DefaultWorkspace,
			},
		},
		{
			name:   "in a workspace",
			answer: reply{status: 200, body: testdata(t, "experiment-get-workspace.json")},
			want: Experiment{
				ID: "17", Name: "probe-experiment", ArtifactLocation: "mlflow-artifacts:/workspaces/probe-ws/17",
				LifecycleStage: StageActive, CreationTime: 1797019493572, LastUpdateTime: 1797019493572,
				Tags: map[string]string{}, Workspace: "probe-ws",
			},
		},
		{
			name: "the times as strings, as other routes of MLflow send their numbers",
			answer: reply{status: 200, body: `{"experiment":{"experiment_id":"7","name":"n","lifecycle_stage":"active",` +
				`"creation_time":"1797019493085","last_update_time":"1797019493086"}}`},
			want: Experiment{
				ID: "7", Name: "n", LifecycleStage: StageActive, CreationTime: 1797019493085, LastUpdateTime: 1797019493086,
				Tags: map[string]string{},
			},
		},
		{
			name:    "an answer without an experiment",
			answer:  reply{status: 200, body: "{}"},
			wantErr: `: the answer has no "experiment" with an id`,
		},
		{
			name:    "an experiment without an id",
			answer:  reply{status: 200, body: `{"experiment":{"name":"n"}}`},
			wantErr: `the answer has no "experiment" with an id`,
		},
		{
			name:    "the login page of a proxy",
			answer:  reply{status: 200, body: "<html><title>Sign in</title></html>"},
			wantErr: "the answer is not the JSON MLflow sends",
		},
		{
			name:    "an id that is no number",
			answer:  reply{status: 400, body: testdata(t, "bad-parameter.json")},
			wantErr: "HTTP 400 INVALID_PARAMETER_VALUE: Invalid experiment ID 'abc'",
		},
		{
			name:    "no experiment of that name",
			answer:  reply{status: 404, body: testdata(t, "experiment-get-by-name-not-found.json")},
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: Could not find experiment with name 'probe-nobody'",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes["GET /api/2.0/mlflow/experiments/get"] = tc.answer
			routes["GET /api/2.0/mlflow/experiments/get-by-name"] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			for by, get := range map[string]func(context.Context, string) (Experiment, error){
				"GetExperiment": c.GetExperiment, "GetExperimentByName": c.GetExperimentByName,
			} {
				got, err := get(t.Context(), "23")
				switch {
				case tc.wantErr == "" && (err != nil || !reflect.DeepEqual(got, tc.want)):
					t.Errorf("%s() =\n  %+v, %v\nwant\n  %+v", by, got, err, tc.want)
				case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
					t.Errorf("%s() = %+v, %v; want an error with %q", by, got, err, tc.wantErr)
				}
			}
		})
	}
}

// The answers that are particular to one call, and the class the provider
// acts on.
func TestExperimentAnswersOfOneCall(t *testing.T) {
	t.Parallel()
	const experiments = " /api/2.0/mlflow/experiments/"
	tests := []struct {
		name      string
		route     string
		answer    reply
		invoke    func(ctx context.Context, c *Client) error
		is        func(error) bool
		wantError string
	}{
		{
			name: "a rename onto a taken name, on SQLite", route: "POST" + experiments + "update",
			answer: reply{status: 400, body: testdata(t, "experiment-rename-taken.json")},
			invoke: func(ctx context.Context, c *Client) error { return c.RenameExperiment(ctx, "23", "probe-plain") },
			is:     IsBadRequest,
			wantError: "POST /api/2.0/mlflow/experiments/update: HTTP 400 BAD_REQUEST: (sqlite3.IntegrityError) UNIQUE " +
				"constraint failed: experiments.workspace, experiments.name",
		},
		{
			name: "a rename onto a taken name, on PostgreSQL", route: "POST" + experiments + "update",
			answer: reply{status: 400, body: testdata(t, "experiment-rename-taken-postgres.json")},
			invoke: func(ctx context.Context, c *Client) error { return c.RenameExperiment(ctx, "23", "probe-plain") },
			is:     IsBadRequest,
			wantError: "POST /api/2.0/mlflow/experiments/update: HTTP 400 BAD_REQUEST: (psycopg.errors.UniqueViolation) " +
				`duplicate key value violates unique constraint "uq_experiments_workspace_name"` + "\n" +
				"DETAIL:  Key (workspace, name)=(default, probe-plain-19765) already exists.",
		},
		{
			// The older releases talk to PostgreSQL through another driver,
			// which sets the statement off with an empty line.
			name: "a rename onto a taken name, on PostgreSQL and MLflow 3.14.0", route: "POST" + experiments + "update",
			answer: reply{status: 400, body: testdata(t, "experiment-rename-taken-postgres-3.14.0.json")},
			invoke: func(ctx context.Context, c *Client) error { return c.RenameExperiment(ctx, "23", "probe-plain") },
			is:     IsBadRequest,
			wantError: "POST /api/2.0/mlflow/experiments/update: HTTP 400 BAD_REQUEST: (psycopg2.errors.UniqueViolation) " +
				`duplicate key value violates unique constraint "uq_experiments_workspace_name"` + "\n" +
				"DETAIL:  Key (workspace, name)=(default, probe-plain-2551) already exists.",
		},
		{
			// The same code as for a taken name, and nothing is taken.
			name: "a name that does not fit the column, on PostgreSQL", route: "POST" + experiments + "update",
			answer: reply{status: 400, body: testdata(t, "experiment-name-too-long-postgres.json")},
			invoke: func(ctx context.Context, c *Client) error { return c.RenameExperiment(ctx, "23", "probe-plain") },
			is:     IsBadRequest,
			wantError: "POST /api/2.0/mlflow/experiments/update: HTTP 400 BAD_REQUEST: " +
				"(psycopg.errors.StringDataRightTruncation) value too long for type character varying(256)",
		},
		{
			name: "a rename of a deleted experiment", route: "POST" + experiments + "update",
			answer: reply{status: 500, body: testdata(t, "experiment-rename-deleted.json")},
			invoke: func(ctx context.Context, c *Client) error { return c.RenameExperiment(ctx, "24", "probe-renamed") },
			is:     IsInvalidState,
			wantError: "POST /api/2.0/mlflow/experiments/update: HTTP 500 INVALID_STATE: Cannot rename a non-active " +
				"experiment.",
		},
		{
			name: "a tag that is not there", route: "POST" + experiments + "delete-experiment-tag",
			answer: reply{status: 404, body: testdata(t, "experiment-tag-not-found.json")},
			invoke: func(ctx context.Context, c *Client) error { return c.DeleteExperimentTag(ctx, "23", "missing") },
			is:     IsNotFound,
			wantError: "POST /api/2.0/mlflow/experiments/delete-experiment-tag: HTTP 404 RESOURCE_DOES_NOT_EXIST: No tag " +
				"with name: missing in experiment with id 23",
		},
		{
			name: "a tag for a deleted experiment", route: "POST" + experiments + "set-experiment-tag",
			answer: reply{status: 400, body: testdata(t, "experiment-tag-on-deleted.json")},
			invoke: func(ctx context.Context, c *Client) error { return c.SetExperimentTag(ctx, "24", "team", "a") },
			is:     func(err error) bool { return hasCode(err, "INVALID_PARAMETER_VALUE") },
			wantError: "POST /api/2.0/mlflow/experiments/set-experiment-tag: HTTP 400 INVALID_PARAMETER_VALUE: The " +
				"experiment 24 must be in the 'active' state. Current state is deleted.",
		},
		{
			name: "a tag value longer than the oldest supported release takes", route: "POST" + experiments + "set-experiment-tag",
			answer: reply{status: 400, body: testdata(t, "experiment-tag-value-too-long-3.14.0.json")},
			invoke: func(ctx context.Context, c *Client) error { return c.SetExperimentTag(ctx, "1", "long", "v") },
			is:     func(err error) bool { return hasCode(err, "INVALID_PARAMETER_VALUE") },
			wantError: "POST /api/2.0/mlflow/experiments/set-experiment-tag: HTTP 400 INVALID_PARAMETER_VALUE: 'value' " +
				"exceeds the maximum length of 5000 characters",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes[tc.route] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			err := tc.invoke(t.Context(), c)
			if err == nil || !tc.is(err) {
				t.Fatalf("the call = %v, not the expected class of error", err)
			}
			if err.Error() != tc.wantError {
				t.Errorf("error =\n  %s\nwant\n  %s", err, tc.wantError)
			}
		})
	}
}

func TestWorkspaceOfAClient(t *testing.T) {
	t.Parallel()
	c, _ := newTestClient(t, "http://mlflow.example", func(cfg *Config) { cfg.Workspace = "team-a" })
	if got := c.Workspace(); got != "team-a" {
		t.Errorf("Workspace() = %q, want the configured one", got)
	}
	if got := c.InWorkspace("team-b").Workspace(); got != "team-b" {
		t.Errorf("InWorkspace(team-b).Workspace() = %q", got)
	}
	if got := c.InWorkspace("").Workspace(); got != "" {
		t.Errorf("InWorkspace(\"\").Workspace() = %q, want empty for the server's default", got)
	}
	if got := c.Workspace(); got != "team-a" {
		t.Errorf("InWorkspace changed the client it was called on: %q", got)
	}
}
