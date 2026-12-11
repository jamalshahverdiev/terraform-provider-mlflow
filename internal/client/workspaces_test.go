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
	calls := make([]apiCall, 0, 1+len(modes))
	calls = append(calls, apiCall{
		name: "CreateWorkspace", route: "POST /api/3.0/mlflow/workspaces",
		invoke: func(ctx context.Context, c *Client) error {
			return c.CreateWorkspace(ctx, "probe-ws")
		},
		wantBody: `{"name":"probe-ws"}`, success: testdata(t, "workspace-create.json"), bare: true,
	})
	for mode, query := range modes {
		calls = append(calls, apiCall{
			name: "DeleteWorkspace with " + query, route: "DELETE /api/3.0/mlflow/workspaces/probe-ws",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteWorkspace(ctx, "probe-ws", mode)
			},
			// The server answers 204 without a body.
			wantQuery: query, repeated: true, bare: true,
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
	create := func(ctx context.Context, c *Client) error { return c.CreateWorkspace(ctx, "probe-ws") }
	remove := func(ctx context.Context, c *Client) error {
		return c.DeleteWorkspace(ctx, "probe-ws", WorkspaceRestrict)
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
