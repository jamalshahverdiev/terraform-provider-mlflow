package client

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func workspaceCalls(t *testing.T) []apiCall {
	t.Helper()
	// The modes as the server spells them, written out: read off the
	// constants, a misspelt constant would agree with itself.
	modes := map[WorkspaceDeleteMode]string{
		WorkspaceRestrict: "mode=RESTRICT", WorkspaceCascade: "mode=CASCADE", WorkspaceSetDefault: "mode=SET_DEFAULT",
	}
	found := testdata(t, "workspace-get.json")
	description, root := "", "s3://probe-bucket/team-a"
	calls := make([]apiCall, 0, 6+len(modes))
	calls = append(calls,
		apiCall{
			name: "CreateWorkspace", route: "POST /api/3.0/mlflow/workspaces",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateWorkspace(ctx, WorkspaceSettings{Name: "probe-ws"})
				return err
			},
			// Neither a description nor an artifact root: the server would
			// keep an empty description as one.
			wantBody: `{"name":"probe-ws"}`, success: testdata(t, "workspace-create.json"), bare: true,
		},
		apiCall{
			name: "CreateWorkspace with everything", route: "POST /api/3.0/mlflow/workspaces",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateWorkspace(ctx, WorkspaceSettings{
					Name: "probe-ws", Description: "Team A", DefaultArtifactRoot: root,
				})
				return err
			},
			wantBody: `{"name":"probe-ws","description":"Team A","default_artifact_root":"s3://probe-bucket/team-a"}`,
			success:  found, bare: true,
		},
		apiCall{
			name: "GetWorkspace", route: "GET /api/3.0/mlflow/workspaces/probe-ws",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.GetWorkspace(ctx, "probe-ws")
				return err
			},
			success: found, repeated: true, bare: true,
		},
		apiCall{
			name: "ListWorkspaces", route: "GET /api/3.0/mlflow/workspaces",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListWorkspaces(ctx)
				return err
			},
			success: testdata(t, "workspaces-list.json"), repeated: true, bare: true,
		},
		apiCall{
			// Only what changes, and an empty text for what goes: a field
			// that is left out stays as it is.
			name: "UpdateWorkspace", route: "PATCH /api/3.0/mlflow/workspaces/probe-ws",
			invoke: func(ctx context.Context, c *Client) error {
				return c.UpdateWorkspace(ctx, "probe-ws", WorkspaceChange{Description: &description})
			},
			wantBody: `{"description":""}`, success: testdata(t, "workspace-get-cleared.json"), repeated: true, bare: true,
		},
		apiCall{
			name: "UpdateWorkspace of the artifact root", route: "PATCH /api/3.0/mlflow/workspaces/probe-ws",
			invoke: func(ctx context.Context, c *Client) error {
				return c.UpdateWorkspace(ctx, "probe-ws", WorkspaceChange{DefaultArtifactRoot: &root})
			},
			wantBody: `{"default_artifact_root":"s3://probe-bucket/team-a"}`, success: found, repeated: true, bare: true,
		},
	)
	for mode, query := range modes {
		calls = append(calls, apiCall{
			name: "DeleteWorkspace with " + query, route: "DELETE /api/3.0/mlflow/workspaces/probe-ws",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteWorkspace(ctx, "probe-ws", mode)
			},
			// The server answers 204 without a body. Not sent again after
			// MLflow's 503: the second answer would be that of a workspace
			// that was never there.
			wantQuery: query, bare: true,
		})
	}
	return calls
}

// The calls about workspaces belong to no workspace: sent with the header
// of the provider's workspace, they would fail when that workspace is the
// one to be created, or the one that was just deleted.
func TestWorkspaceRequests(t *testing.T) {
	t.Parallel()
	checkRequests(t, workspaceCalls(t))
}

func TestWorkspaceFailures(t *testing.T) {
	t.Parallel()
	checkFailures(t, workspaceCalls(t))
}

func TestWorkspaceAnswers(t *testing.T) {
	t.Parallel()
	create := func(ctx context.Context, c *Client) error {
		_, err := c.CreateWorkspace(ctx, WorkspaceSettings{Name: "probe-ws"})
		return err
	}
	read := func(ctx context.Context, c *Client) error {
		_, err := c.GetWorkspace(ctx, "probe-none")
		return err
	}
	root := "relative/path"
	update := func(ctx context.Context, c *Client) error {
		return c.UpdateWorkspace(ctx, "probe-ws", WorkspaceChange{DefaultArtifactRoot: &root})
	}
	move := func(ctx context.Context, c *Client) error {
		return c.DeleteWorkspace(ctx, "probe-ws", WorkspaceSetDefault)
	}
	remove := func(ctx context.Context, c *Client) error {
		return c.DeleteWorkspace(ctx, "probe-ws", WorkspaceRestrict)
	}
	list := func(ctx context.Context, c *Client) error {
		_, err := c.ListWorkspaces(ctx)
		return err
	}
	tests := []struct {
		name      string
		route     string
		answer    reply
		invoke    func(ctx context.Context, c *Client) error
		is        func(error) bool
		wantError string
	}{
		{
			name: "the workspace exists already", route: "POST /api/3.0/mlflow/workspaces",
			answer: reply{status: 400, body: testdata(t, "workspace-already-exists.json")},
			invoke: create, is: IsAlreadyExists,
			wantError: "POST /api/3.0/mlflow/workspaces: HTTP 400 RESOURCE_ALREADY_EXISTS: Workspace 'probe-ws' already " +
				"exists. Error: (sqlite3.IntegrityError) UNIQUE constraint failed: workspaces.name",
		},
		{
			name: "create on a server without workspaces", route: "POST /api/3.0/mlflow/workspaces",
			answer: reply{status: 503, body: testdata(t, "workspaces-disabled.txt")},
			invoke: create, is: IsFeatureDisabled,
			wantError: "POST /api/3.0/mlflow/workspaces: HTTP 503, and the body is not an MLflow error: Endpoint: " +
				"/api/3.0/mlflow/workspaces disabled because the server is running without workspaces support. To " +
				"enable workspace, run `mlflow server` with `--enable-workspaces`",
		},
		{
			name: "the list on a server without workspaces", route: "GET /api/3.0/mlflow/workspaces",
			answer: reply{status: 503, body: testdata(t, "workspaces-disabled.txt")},
			invoke: list, is: IsFeatureDisabled,
			wantError: "GET /api/3.0/mlflow/workspaces: HTTP 503, and the body is not an MLflow error: Endpoint: " +
				"/api/3.0/mlflow/workspaces disabled because the server is running without workspaces support. To " +
				"enable workspace, run `mlflow server` with `--enable-workspaces`",
		},
		{
			// A 500 that is final: the workspace holds an experiment, also
			// one that was deleted and not removed for good.
			name: "the workspace is not empty", route: "DELETE /api/3.0/mlflow/workspaces/probe-ws",
			answer: reply{status: 500, body: testdata(t, "invalid-state.json")},
			invoke: remove, is: IsInvalidState,
			wantError: "DELETE /api/3.0/mlflow/workspaces/probe-ws: HTTP 500 INVALID_STATE: Cannot delete workspace " +
				"'probe-ws': table 'experiments' still contains 1 resource(s). Remove or reassign them before deleting " +
				"the workspace.",
		},
		{
			// About the workspace that is the object of the call, so it is
			// "not found", and not the class for a request that was sent to
			// a workspace the server does not have.
			name: "the workspace does not exist", route: "DELETE /api/3.0/mlflow/workspaces/probe-ws",
			answer: reply{status: 404, body: `{"error_code":"RESOURCE_DOES_NOT_EXIST","message":"Workspace 'probe-ws' not found"}`},
			invoke: remove, is: IsNotFound,
			wantError: "DELETE /api/3.0/mlflow/workspaces/probe-ws: HTTP 404 RESOURCE_DOES_NOT_EXIST: Workspace 'probe-ws' " +
				"not found",
		},
		{
			// The same for a read, which is what lets a workspace leave
			// the state of its resource.
			name: "a read of a workspace that does not exist", route: "GET /api/3.0/mlflow/workspaces/probe-none",
			answer: reply{status: 404, body: testdata(t, "workspace-get-not-found.json")},
			invoke: read, is: IsNotFound,
			wantError: "GET /api/3.0/mlflow/workspaces/probe-none: HTTP 404 RESOURCE_DOES_NOT_EXIST: Workspace " +
				"'probe-none' not found",
		},
		{
			// The basic-auth app, to a user without a role in the workspace:
			// the same for a workspace that exists and for one that does
			// not, so never "not found".
			name: "a read that the auth app refuses", route: "GET /api/3.0/mlflow/workspaces/probe-none",
			answer: reply{status: 403, body: testdata(t, "forbidden.txt")},
			invoke: read, is: IsPermissionDenied,
			wantError: "GET /api/3.0/mlflow/workspaces/probe-none: HTTP 403, and the body is not an MLflow error: " +
				"Permission denied",
		},
		{
			name: "an artifact root the server does not take", route: "PATCH /api/3.0/mlflow/workspaces/probe-ws",
			answer: reply{status: 400, body: testdata(t, "workspace-artifact-root-refused.json")},
			invoke: update, is: IsInvalidParameter,
			wantError: "PATCH /api/3.0/mlflow/workspaces/probe-ws: HTTP 400 INVALID_PARAMETER_VALUE: Invalid value for " +
				"'default_artifact_root'. Expected a URI (for example 's3://bucket/prefix' or 'mlflow-artifacts:/prefix') " +
				"or an absolute path, got 'relative/path'.",
		},
		{
			// What the provider leaves to the server, whose sentence it
			// passes on: every tested release refuses params as it refuses
			// a fragment.
			name: "an artifact root with params", route: "PATCH /api/3.0/mlflow/workspaces/probe-ws",
			answer: reply{status: 400, body: testdata(t, "workspace-artifact-root-params.json")},
			invoke: update, is: IsInvalidParameter,
			wantError: "PATCH /api/3.0/mlflow/workspaces/probe-ws: HTTP 400 INVALID_PARAMETER_VALUE: " +
				"'default_artifact_root' URL can't include fragments or params.",
		},
		{
			// Final, like the refusal of a workspace that is not empty:
			// nothing was moved.
			name: "names that are taken in the default workspace", route: "DELETE /api/3.0/mlflow/workspaces/probe-ws",
			answer: reply{status: 500, body: testdata(t, "workspace-set-default-conflict.json")},
			invoke: move, is: IsInvalidState,
			wantError: "DELETE /api/3.0/mlflow/workspaces/probe-ws: HTTP 500 INVALID_STATE: Cannot reassign resources " +
				"from workspace 'probe-ws' to 'default': the following resources already exist in the default workspace " +
				"and would cause conflicts:\n  - registered_models: 'probe-model'\n  - secrets: 'probe-secret'\nRename or " +
				"remove the conflicting resources before retrying.",
		},
		{
			// The two older tested releases say that a secret's name is
			// taken with the words of the database. The statement is cut.
			name:   "the name of a secret that is taken in the default workspace, before MLflow 3.18",
			route:  "DELETE /api/3.0/mlflow/workspaces/probe-ws",
			answer: reply{status: 500, body: testdata(t, "workspace-set-default-conflict-3.15.2.json")},
			invoke: move, is: IsInvalidState,
			wantError: "DELETE /api/3.0/mlflow/workspaces/probe-ws: HTTP 500 INVALID_STATE: Cannot delete workspace " +
				"'probe-ws': resources in this workspace conflict with existing resources in the 'default' workspace. " +
				"Resolve naming conflicts before deleting. Error: (sqlite3.IntegrityError) UNIQUE constraint failed: " +
				"secrets.workspace, secrets.secret_name",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes["GET /api/3.0/mlflow/server-info"] = reply{
				status: http.StatusOK, body: `{"store_type":"SqlStore","workspaces_enabled":true}`,
			}
			routes[tc.route] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			// From a client that works in that very workspace, as the test
			// that cleans up after itself does.
			err := tc.invoke(t.Context(), c.InWorkspace("probe-ws"))
			if err == nil || !tc.is(err) {
				t.Fatalf("the call = %v, not the expected class of error", err)
			}
			if IsWorkspaceMissing(err) {
				t.Errorf("the call = %v, which must not read as a request to a missing workspace", err)
			}
			if err.Error() != tc.wantError {
				t.Errorf("error =\n  %s\nwant\n  %s", err, tc.wantError)
			}
		})
	}
}

// The list is what the server shows the user who asks, with all it has of
// each workspace. A user who was given no role is shown none, which is an
// answer without the list.
func TestListWorkspaces(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		answer  string
		want    []Workspace
		wantErr string
	}{
		{
			name: "every workspace of a server", answer: testdata(t, "workspaces-list.json"),
			want: []Workspace{
				{Name: "default", Description: "Default workspace for legacy resources"},
				{Name: "probe-bare"},
				// A description that was given as an empty text, or taken away.
				{Name: "probe-cleared"},
				{
					Name: "probe-ws", Description: "Team A", DefaultArtifactRoot: "s3://probe-bucket/team-a",
					TraceArchival: &TraceArchivalConfig{Location: "s3://probe-bucket/traces", Retention: "30d"},
				},
			},
		},
		{name: "a user who is shown none", answer: testdata(t, "empty.json")},
		{
			// JSON that is not what MLflow answers is no list of workspaces.
			name: "a workspace without a name", answer: `{"workspaces":[{"description":"nameless"}]}`,
			wantErr: "GET /api/3.0/mlflow/workspaces: the answer has a workspace without a name",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes["GET /api/3.0/mlflow/server-info"] = reply{
				status: http.StatusOK, body: `{"store_type":"SqlStore","workspaces_enabled":true}`,
			}
			routes["GET /api/3.0/mlflow/workspaces"] = reply{status: http.StatusOK, body: tc.answer}
			c, _ := newTestClient(t, newFake(t, routes).URL)

			got, err := c.ListWorkspaces(t.Context())
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("ListWorkspaces() = %+v, %v; want the error %q", got, err, tc.wantErr)
				}
				return
			}
			same := func(a, b Workspace) bool {
				return a.WorkspaceSettings == b.WorkspaceSettings && (a.TraceArchival == nil) == (b.TraceArchival == nil) &&
					(a.TraceArchival == nil || *a.TraceArchival == *b.TraceArchival)
			}
			if err != nil || !slices.EqualFunc(got, tc.want, same) {
				t.Fatalf("ListWorkspaces() = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

// A name is one segment of the path, whatever it holds. The server reads
// the path after unescaping it, so only the path as it was sent tells
// whether a slash in the name was escaped.
func TestDeleteWorkspaceEscapesTheName(t *testing.T) {
	t.Parallel()
	var sent []string
	server := newFakeFunc(t, func(r *http.Request) reply {
		if answer, ok := authServer(t)[r.Method+" "+r.URL.Path]; ok && r.URL.Path != "/api/3.0/mlflow/server-info" {
			return answer
		}
		if r.URL.Path == "/api/3.0/mlflow/server-info" {
			return reply{status: http.StatusOK, body: `{"store_type":"SqlStore","workspaces_enabled":true}`}
		}
		sent = append(sent, r.Method+" "+r.RequestURI)
		return reply{status: http.StatusNoContent}
	})
	c, _ := newTestClient(t, server.URL)
	if err := c.DeleteWorkspace(t.Context(), "a/b c", WorkspaceCascade); err != nil {
		t.Fatal(err)
	}
	if want := []string{"DELETE /api/3.0/mlflow/workspaces/a%2Fb%20c?mode=CASCADE"}; !slices.Equal(sent, want) {
		t.Errorf("the client sent %q, want %q", sent, want)
	}
}

// Whether the server has the workspace a client works in is asked with the
// version route and the header of that workspace, which every user may
// send. Only the answer about the workspace is proof that it is missing.
func TestPingWorkspace(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		workspace string
		// answer is what the server says to the version route when the
		// request carries the header of a workspace.
		answer      reply
		wantHeader  string
		wantMissing bool
		wantErr     string // empty: success
	}{
		{name: "a workspace the server has", workspace: "probe-ws", answer: reply{status: 200, body: "3.18.1"}, wantHeader: "probe-ws"},
		{
			name: "a workspace the server does not have", workspace: "team-a",
			answer:     reply{status: 404, body: testdata(t, "workspace-not-found.json")},
			wantHeader: "team-a", wantMissing: true,
			wantErr: `GET /version: HTTP 404 RESOURCE_DOES_NOT_EXIST: Workspace 'team-a' not found; the request was sent to ` +
				`the workspace "team-a", which the server does not have`,
		},
		{
			// It says nothing about the workspace.
			name: "a refusal", workspace: "probe-ws", answer: reply{status: 403, body: testdata(t, "forbidden.txt")},
			wantHeader: "probe-ws", wantErr: "GET /version: HTTP 403",
		},
		{name: "no workspace: the default one, which is not named", answer: reply{status: 200, body: "3.18.1"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			identity := authServer(t)
			identity["GET /api/3.0/mlflow/server-info"] = reply{
				status: http.StatusOK, body: `{"store_type":"SqlStore","workspaces_enabled":true}`,
			}
			server := newFakeFunc(t, func(r *http.Request) reply {
				if r.URL.Path == "/version" && r.Header.Get(workspaceHeader) != "" {
					return tc.answer
				}
				return identity[r.Method+" "+r.URL.Path]
			})
			c, _ := newTestClient(t, server.URL)

			err := c.InWorkspace(tc.workspace).PingWorkspace(t.Context())
			switch {
			case tc.wantErr == "" && err != nil:
				t.Errorf("PingWorkspace() = %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("PingWorkspace() = %v, want an error with %q", err, tc.wantErr)
			}
			if got := IsWorkspaceMissing(err); got != tc.wantMissing {
				t.Errorf("IsWorkspaceMissing = %t, want %t: %v", got, tc.wantMissing, err)
			}
			requests := server.seenRequests()
			last := requests[len(requests)-1]
			if last.method != http.MethodGet || last.path != "/version" || last.header.Get(workspaceHeader) != tc.wantHeader {
				t.Errorf("the last request = %s %s in the workspace %q, want GET /version in %q",
					last.method, last.path, last.header.Get(workspaceHeader), tc.wantHeader)
			}
		})
	}
}

// The answers a workspace is read from: with everything a workspace can
// have, and after an update took the description and the artifact root
// away, which leaves an empty description behind.
func TestGetWorkspace(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		body string
		want Workspace
	}{
		{
			name: "everything", body: testdata(t, "workspace-get.json"),
			want: Workspace{
				WorkspaceSettings: WorkspaceSettings{
					Name: "probe-ws", Description: "Team A", DefaultArtifactRoot: "s3://probe-bucket/team-a",
				},
				TraceArchival: &TraceArchivalConfig{Location: "s3://probe-bucket/traces", Retention: "30d"},
			},
		},
		{
			name: "after the description and the root were taken away", body: testdata(t, "workspace-get-cleared.json"),
			want: Workspace{
				WorkspaceSettings: WorkspaceSettings{Name: "probe-ws"},
				TraceArchival:     &TraceArchivalConfig{Location: "s3://probe-bucket/traces", Retention: "30d"},
			},
		},
		{
			name: "nothing but the name", body: testdata(t, "workspace-create.json"),
			want: Workspace{WorkspaceSettings: WorkspaceSettings{Name: "probe-ws"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes["GET /api/3.0/mlflow/workspaces/probe-ws"] = reply{status: http.StatusOK, body: tc.body}
			c, _ := newTestClient(t, newFake(t, routes).URL)
			got, err := c.GetWorkspace(t.Context(), "probe-ws")
			if err != nil {
				t.Fatal(err)
			}
			if got.WorkspaceSettings != tc.want.WorkspaceSettings {
				t.Errorf("GetWorkspace() = %+v, want %+v", got.WorkspaceSettings, tc.want.WorkspaceSettings)
			}
			if (got.TraceArchival == nil) != (tc.want.TraceArchival == nil) ||
				(got.TraceArchival != nil && *got.TraceArchival != *tc.want.TraceArchival) {
				t.Errorf("the trace archival configuration = %+v, want %+v", got.TraceArchival, tc.want.TraceArchival)
			}
		})
	}
}

// A success that is not a workspace is no success: to a create it is an
// answer that was lost.
func TestWorkspaceAnswerWithoutAWorkspace(t *testing.T) {
	t.Parallel()
	// Without the key, and with a workspace that has no name.
	for name, body := range map[string]string{"an empty object": testdata(t, "empty.json"), "a workspace without a name": `{"workspace":{}}`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes["GET /api/3.0/mlflow/server-info"] = reply{
				status: http.StatusOK, body: `{"store_type":"SqlStore","workspaces_enabled":true}`,
			}
			routes["POST /api/3.0/mlflow/workspaces"] = reply{status: http.StatusCreated, body: body}
			routes["GET /api/3.0/mlflow/workspaces/probe-ws"] = reply{status: http.StatusOK, body: body}
			c, _ := newTestClient(t, newFake(t, routes).URL)

			_, err := c.CreateWorkspace(t.Context(), WorkspaceSettings{Name: "probe-ws"})
			if err == nil || !IsAmbiguousWrite(err) || !strings.Contains(err.Error(), `the answer has no "workspace" with a name`) {
				t.Errorf("CreateWorkspace() = %v, want an answer that says nothing of the workspace", err)
			}
			_, err = c.GetWorkspace(t.Context(), "probe-ws")
			if err == nil || IsAmbiguousWrite(err) || IsNotFound(err) ||
				!strings.Contains(err.Error(), `the answer has no "workspace" with a name`) {
				t.Errorf("GetWorkspace() = %v, want an error that is neither a lost write nor a missing workspace", err)
			}
		})
	}
}

// The update of the tests: the one request that sets the trace archival
// configuration, which no request of the provider names.
func TestUpdateWorkspaceTraceArchival(t *testing.T) {
	t.Parallel()
	routes := authServer(t)
	routes["PATCH /api/3.0/mlflow/workspaces/probe-ws"] = reply{status: http.StatusOK, body: testdata(t, "workspace-get.json")}
	server := newFake(t, routes)
	c, _ := newTestClient(t, server.URL)
	err := c.UpdateWorkspace(t.Context(), "probe-ws", WorkspaceChange{
		TraceArchival: &TraceArchivalConfig{Location: "s3://probe-bucket/traces", Retention: "30d"},
	})
	if err != nil {
		t.Fatal(err)
	}
	requests := server.seenRequests()
	want := `{"trace_archival_config":{"location":"s3://probe-bucket/traces","retention":"30d"}}`
	if got := requests[len(requests)-1].body; got != want {
		t.Errorf("body = %s\nwant   %s", got, want)
	}
}

// The table a refusal names is read off the words of the tested releases,
// and off nothing else.
func TestNonEmptyTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{name: "a workspace with an experiment", status: 500, body: testdata(t, "invalid-state.json"), want: "experiments"},
		{
			// The list of the webhooks of that workspace was empty.
			name: "a workspace with a webhook that was deleted", status: 500,
			body: testdata(t, "workspace-not-empty-deleted-webhook.json"), want: TableOfDeletedWebhooks,
		},
		{name: "names that are taken in the default workspace", status: 500, body: testdata(t, "workspace-set-default-conflict.json")},
		{name: "another refusal in that code", status: 500, body: testdata(t, "experiment-rename-deleted.json")},
		{name: "a workspace that does not exist", status: 404, body: testdata(t, "workspace-get-not-found.json")},
		{
			name: "the words of a table in another code", status: 400,
			body: `{"error_code":"BAD_REQUEST","message":"table 'webhooks' still contains 1 resource(s)"}`,
		},
		{name: "no answer of MLflow", status: 502, body: "<html><title>502 Bad Gateway</title></html>"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes["DELETE /api/3.0/mlflow/workspaces/probe-ws"] = reply{status: tc.status, body: tc.body}
			c, _ := newTestClient(t, newFake(t, routes).URL)
			err := c.DeleteWorkspace(t.Context(), "probe-ws", WorkspaceRestrict)
			if err == nil {
				t.Fatal("the delete succeeded")
			}
			if got := NonEmptyTable(err); got != tc.want {
				t.Errorf("NonEmptyTable(%v) = %q, want %q", err, got, tc.want)
			}
		})
	}
	if got := NonEmptyTable(nil); got != "" {
		t.Errorf("NonEmptyTable(nil) = %q", got)
	}
}
