package client

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// class names the one helper that must be true for an answer; all others
// must be false. "none" is an MLflow error the provider has no class for.
type class string

const (
	classNotFound         class = "not found"
	classAlreadyExists    class = "already exists"
	classInvalidState     class = "invalid state"
	classBadRequest       class = "bad request"
	classInvalidParameter class = "invalid parameter"
	classFeatureDisabled  class = "feature disabled"
	classNotImplemented   class = "not implemented"
	classUnauthenticated  class = "unauthenticated"
	classPermissionDenied class = "permission denied"
	classHostRefused      class = "host refused"
	classRedirect         class = "redirect"
	classWorkspaceMissing class = "workspace missing"
	classAmbiguousWrite   class = "ambiguous write"
	classRouteMissing     class = "route missing" // also "not MLflow"
	classNotMLflow        class = "not MLflow"
	classNone             class = "none"
)

func classesOf(err error) []class {
	checks := []struct {
		is   func(error) bool
		name class
	}{
		{IsNotFound, classNotFound},
		{IsAlreadyExists, classAlreadyExists},
		{IsInvalidState, classInvalidState},
		{IsBadRequest, classBadRequest},
		{IsInvalidParameter, classInvalidParameter},
		{IsFeatureDisabled, classFeatureDisabled},
		{IsNotImplemented, classNotImplemented},
		{IsUnauthenticated, classUnauthenticated},
		{IsPermissionDenied, classPermissionDenied},
		{IsHostRefused, classHostRefused},
		{IsRedirect, classRedirect},
		{IsWorkspaceMissing, classWorkspaceMissing},
		{IsAmbiguousWrite, classAmbiguousWrite},
		{IsRouteMissing, classRouteMissing},
		{IsNotMLflow, classNotMLflow},
	}
	var found []class
	for _, check := range checks {
		if check.is(err) {
			found = append(found, check.name)
		}
	}
	return found
}

func TestErrorClassification(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		method string // GET when empty
		status int
		body   string // a file of testdata, or literal text when it starts with "="
		// workspace is the workspace the request was sent to, if any.
		workspace   string
		location    string
		wantClasses []class
		wantCode    string
		wantError   string
	}{
		{
			name: "object not found", status: 404, body: "not-found.json",
			wantClasses: []class{classNotFound}, wantCode: "RESOURCE_DOES_NOT_EXIST",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 404 RESOURCE_DOES_NOT_EXIST: No Experiment with id=987654 exists",
		},
		{
			// Not "not found": a Read would drop every object of a state
			// from it because the workspace is misspelt.
			name: "the workspace the request was sent to does not exist", status: 404, body: "workspace-not-found.json",
			workspace:   "team-a",
			wantClasses: []class{classWorkspaceMissing}, wantCode: "RESOURCE_DOES_NOT_EXIST",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 404 RESOURCE_DOES_NOT_EXIST: Workspace 'team-a' not found; " +
				`the request was sent to the workspace "team-a", which the server does not have, so this says ` +
				"nothing about the object itself",
		},
		{
			// The same answer to a request that went to no workspace, or to
			// another one, is about the object: a workspace that was asked for
			// by its name.
			name: "a workspace that is the object of the call does not exist", status: 404, body: "workspace-not-found.json",
			wantClasses: []class{classNotFound}, wantCode: "RESOURCE_DOES_NOT_EXIST",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 404 RESOURCE_DOES_NOT_EXIST: Workspace 'team-a' not found",
		},
		{
			name: "another workspace than the one of the request does not exist", status: 404, body: "workspace-not-found.json",
			workspace:   "team-b",
			wantClasses: []class{classNotFound}, wantCode: "RESOURCE_DOES_NOT_EXIST",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 404 RESOURCE_DOES_NOT_EXIST: Workspace 'team-a' not found",
		},
		{
			name: "an object not found in a workspace that exists", status: 404, body: "not-found.json",
			workspace:   "team-a",
			wantClasses: []class{classNotFound}, wantCode: "RESOURCE_DOES_NOT_EXIST",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 404 RESOURCE_DOES_NOT_EXIST: No Experiment with id=987654 exists",
		},
		{
			name: "already exists is a 400", status: 400, body: "already-exists.json",
			wantClasses: []class{classAlreadyExists}, wantCode: "RESOURCE_ALREADY_EXISTS",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 400 RESOURCE_ALREADY_EXISTS: Experiment(name=probe-exists) " +
				"already exists. Error: (sqlite3.IntegrityError) UNIQUE constraint failed: " +
				"experiments.workspace, experiments.name",
		},
		{
			name: "duplicate user, with the password hash in the statement", status: 400,
			body:        "user-already-exists-3.14.0.json",
			wantClasses: []class{classAlreadyExists}, wantCode: "RESOURCE_ALREADY_EXISTS",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 400 RESOURCE_ALREADY_EXISTS: User (username=probe-user) " +
				"already exists. Error: (sqlite3.IntegrityError) UNIQUE constraint failed: users.username",
		},
		{
			// The error of the database, passed on under a code of its own:
			// not "already exists", whatever the database meant.
			name: "a rename onto a taken name", status: 400, body: "experiment-rename-taken.json",
			wantClasses: []class{classBadRequest}, wantCode: "BAD_REQUEST",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 400 BAD_REQUEST: (sqlite3.IntegrityError) UNIQUE constraint " +
				"failed: experiments.workspace, experiments.name",
		},
		{
			name: "bad parameter", status: 400, body: "bad-parameter.json",
			wantClasses: []class{classInvalidParameter}, wantCode: "INVALID_PARAMETER_VALUE",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 400 INVALID_PARAMETER_VALUE: Invalid experiment ID 'abc'. " +
				"Experiment ID must be a valid integer.",
		},
		{
			// The refusal of the auth app to rename a model that a role's
			// permission names: a rule of the server, under the code of a
			// value that is not valid.
			name: "a rename that a permission of a role stands against", method: "POST", status: 400,
			body:        "registered-model-rename-granted.json",
			wantClasses: []class{classInvalidParameter}, wantCode: "INVALID_PARAMETER_VALUE",
			wantError: "POST /api/2.0/mlflow/thing: HTTP 400 INVALID_PARAMETER_VALUE: Cannot rename 'probe-held' to " +
				"'probe-held-2' because role grants reference these names by exact name (role 'probe-readers-4353' " +
				"has READ on registered_model 'probe-held'). Renaming would change which model or prompt those grants " +
				"apply to. An admin must update or remove these role grants before the rename.",
		},
		{
			// The message ends with the statement and the name of the
			// model that was to be renamed; the client cuts it there.
			name: "a model rename onto a taken name", method: "POST", status: 400,
			body:        "registered-model-rename-taken.json",
			wantClasses: []class{classAlreadyExists}, wantCode: "RESOURCE_ALREADY_EXISTS",
			wantError: "POST /api/2.0/mlflow/thing: HTTP 400 RESOURCE_ALREADY_EXISTS: Registered Model " +
				"(name=probe-model) already exists. Error: (raised as a result of Query-invoked autoflush; consider " +
				"using a session.no_autoflush block if this flush is occurring prematurely)\n(sqlite3.IntegrityError) " +
				"UNIQUE constraint failed: registered_models.workspace, registered_models.name",
		},
		{
			name: "invalid state is a 500", status: 500, body: "invalid-state.json",
			wantClasses: []class{classInvalidState}, wantCode: "INVALID_STATE",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 500 INVALID_STATE: Cannot delete workspace 'probe-ws': table " +
				"'experiments' still contains 1 resource(s). Remove or reassign them before deleting the workspace.",
		},
		{
			name: "feature disabled is a 500", status: 500, body: "feature-disabled.json",
			wantClasses: []class{classFeatureDisabled}, wantCode: "FEATURE_DISABLED",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 500 FEATURE_DISABLED: Workspace APIs are not available: " +
				"workspaces are not enabled on this server",
		},
		{
			// The gateway is switched off. The status is one of a server at
			// fault, and the write was not applied: nothing ambiguous.
			name: "not implemented is a 501", method: "POST", status: 501, body: "gateway-disabled.json",
			wantClasses: []class{classNotImplemented}, wantCode: "NOT_IMPLEMENTED",
			wantError: "POST /api/2.0/mlflow/thing: HTTP 501 NOT_IMPLEMENTED: The AI Gateway feature is disabled. " +
				"Set MLFLOW_ENABLE_AI_GATEWAY=true to enable it.",
		},
		{
			// The delete of a model definition that an endpoint uses.
			name: "a refusal for what is in use is a 500", method: "DELETE", status: 500,
			body:        "gateway-model-definition-in-use.json",
			wantClasses: []class{classInvalidState}, wantCode: "INVALID_STATE",
			wantError: "DELETE /api/2.0/mlflow/thing: HTTP 500 INVALID_STATE: Cannot delete model definition that is " +
				"currently in use by endpoints. Detach it from all endpoints first.",
		},
		{
			// The message ends with the statement and its parameters, among
			// them the encrypted value of the secret; the client cuts it there.
			name: "a secret name longer than its column", method: "POST", status: 400,
			body:        "gateway-secret-name-too-long-postgres.json",
			wantClasses: []class{classBadRequest}, wantCode: "BAD_REQUEST",
			wantError: "POST /api/2.0/mlflow/thing: HTTP 400 BAD_REQUEST: (psycopg.errors.StringDataRightTruncation) " +
				"value too long for type character varying(255)",
		},
		{
			name: "unauthenticated, plain text", status: 401, body: "unauthenticated.txt",
			wantClasses: []class{classUnauthenticated},
			wantError: "GET /api/2.0/mlflow/thing: HTTP 401, and the body is not an MLflow error: You are not " +
				"authenticated. Please see https://www.mlflow.org/docs/latest/auth/index.html#authenticating-to-mlflow " +
				"on how to authenticate.",
		},
		{
			name: "forbidden, plain text", status: 403, body: "forbidden.txt",
			wantClasses: []class{classPermissionDenied},
			wantError:   "GET /api/2.0/mlflow/thing: HTTP 403, and the body is not an MLflow error: Permission denied",
		},
		{
			// Not "permission denied": the server never looked at the user.
			name: "a host name the server does not accept", status: 403, body: "host-refused.txt",
			wantClasses: []class{classHostRefused},
			wantError: "GET /api/2.0/mlflow/thing: HTTP 403, and the body is not an MLflow error: Invalid Host " +
				"header - possible DNS rebinding attack detected",
		},
		{
			name: "forbidden as an MLflow error", status: 403,
			body:        `={"error_code": "PERMISSION_DENIED", "message": "no"}`,
			wantClasses: []class{classPermissionDenied}, wantCode: "PERMISSION_DENIED",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 403 PERMISSION_DENIED: no",
		},
		{
			// The code decides here too; MLflow may send it with any status.
			name: "permission denied by its code alone", status: 400,
			body:        `={"error_code": "PERMISSION_DENIED", "message": "no"}`,
			wantClasses: []class{classPermissionDenied}, wantCode: "PERMISSION_DENIED",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 400 PERMISSION_DENIED: no",
		},
		{
			name: "a redirect that was not followed", status: 308, body: "=", location: "https://sso.example/login",
			wantClasses: []class{classRedirect},
			wantError:   "GET /api/2.0/mlflow/thing: HTTP 308, a redirect to https://sso.example/login that was not followed",
		},
		{
			name: "a moved page with a body is a redirect, not a stranger's answer", status: 301,
			body: "=<html><title>Moved</title></html>", location: "https://other.example/elsewhere",
			wantClasses: []class{classRedirect},
			wantError: "GET /api/2.0/mlflow/thing: HTTP 301, a redirect to https://other.example/elsewhere " +
				"that was not followed",
		},
		{
			name: "a write that MLflow answers with temporarily unavailable", method: "POST", status: 503,
			body:        "temporarily-unavailable.json",
			wantClasses: []class{classAmbiguousWrite}, wantCode: "TEMPORARILY_UNAVAILABLE",
			wantError: "POST /api/2.0/mlflow/thing: HTTP 503 TEMPORARILY_UNAVAILABLE: (sqlite3.OperationalError) " +
				"database is locked; the server may have applied the request all the same",
		},
		{
			name: "a read that MLflow answers with temporarily unavailable", status: 503,
			body:        "temporarily-unavailable.json",
			wantClasses: []class{classNone}, wantCode: "TEMPORARILY_UNAVAILABLE",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 503 TEMPORARILY_UNAVAILABLE: (sqlite3.OperationalError) " +
				"database is locked",
		},
		{
			name: "a write whose answer a proxy lost", method: "DELETE", status: 504, body: "=<html><body>timeout</body></html>",
			wantClasses: []class{classAmbiguousWrite, classNotMLflow},
			wantError: "DELETE /api/2.0/mlflow/thing: HTTP 504, and the body is not an MLflow error: an HTML page; " +
				"the server may have applied the request all the same",
		},
		{
			name: "missing route, the 404 page", status: 404, body: "missing-route.html",
			wantClasses: []class{classRouteMissing, classNotMLflow},
			wantError: "GET /api/2.0/mlflow/thing: HTTP 404, and the body is not an MLflow error: " +
				`an HTML page titled "404 Not Found"`,
		},
		{
			name: "wrong method, the 405 page", status: 405, body: "method-not-allowed.html",
			wantClasses: []class{classNotMLflow},
			wantError: "GET /api/2.0/mlflow/thing: HTTP 405, and the body is not an MLflow error: " +
				`an HTML page titled "405 Method Not Allowed"`,
		},
		{
			name: "workspace route on a server without workspaces", status: 503, body: "workspaces-disabled.txt",
			wantClasses: []class{classFeatureDisabled},
			wantError: "GET /api/2.0/mlflow/thing: HTTP 503, and the body is not an MLflow error: Endpoint: " +
				"/api/3.0/mlflow/workspaces disabled because the server is running without workspaces support. " +
				"To enable workspace, run `mlflow server` with `--enable-workspaces`",
		},
		{
			// A 503 that says for certain that nothing happened, so the
			// write is not one of those that may have been applied.
			name: "a write to a workspace route on a server without workspaces", method: "POST", status: 503,
			body:        "workspaces-disabled.txt",
			wantClasses: []class{classFeatureDisabled},
			wantError: "POST /api/2.0/mlflow/thing: HTTP 503, and the body is not an MLflow error: Endpoint: " +
				"/api/3.0/mlflow/workspaces disabled because the server is running without workspaces support. " +
				"To enable workspace, run `mlflow server` with `--enable-workspaces`",
		},
		{
			name: "a proxy's bad gateway page without a title", status: 502, body: "=<html><body>upstream down</body></html>",
			wantClasses: []class{classNotMLflow},
			wantError:   "GET /api/2.0/mlflow/thing: HTTP 502, and the body is not an MLflow error: an HTML page",
		},
		{
			name: "malformed JSON", status: 500, body: `={"error_code": "INVALID_STA`,
			wantClasses: []class{classNotMLflow},
			wantError:   `GET /api/2.0/mlflow/thing: HTTP 500, and the body is not an MLflow error: {"error_code": "INVALID_STA`,
		},
		{
			name: "JSON of another shape", status: 422, body: `={"detail": "Unprocessable"}`,
			wantClasses: []class{classNotMLflow},
			wantError:   `GET /api/2.0/mlflow/thing: HTTP 422, and the body is not an MLflow error: {"detail": "Unprocessable"}`,
		},
		{
			name: "a JSON array", status: 400, body: `=["RESOURCE_DOES_NOT_EXIST"]`,
			wantClasses: []class{classNotMLflow},
			wantError:   `GET /api/2.0/mlflow/thing: HTTP 400, and the body is not an MLflow error: ["RESOURCE_DOES_NOT_EXIST"]`,
		},
		{
			name: "empty body", status: 404, body: "=",
			wantClasses: []class{classRouteMissing, classNotMLflow},
			wantError:   "GET /api/2.0/mlflow/thing: HTTP 404 with an empty body",
		},
		{
			name: "the code decides, not the status", status: 404,
			body:        `={"error_code": "RESOURCE_ALREADY_EXISTS", "message": "there"}`,
			wantClasses: []class{classAlreadyExists}, wantCode: "RESOURCE_ALREADY_EXISTS",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 404 RESOURCE_ALREADY_EXISTS: there",
		},
		{
			name: "a 401 keeps its class with an MLflow code", status: 401,
			body:        `={"error_code": "UNAUTHENTICATED", "message": "who"}`,
			wantClasses: []class{classUnauthenticated}, wantCode: "UNAUTHENTICATED",
			wantError: "GET /api/2.0/mlflow/thing: HTTP 401 UNAUTHENTICATED: who",
		},
	}
	// Read here, on the goroutine of the test, and not by the server.
	bodies := make([]string, len(tests))
	for index, tc := range tests {
		body, literal := strings.CutPrefix(tc.body, "=")
		if !literal {
			body = testdata(t, tc.body)
		}
		bodies[index] = body
	}
	// Through a server and the client, so that the classes are those of the
	// error a caller gets, with what the client adds to it. One server
	// answers every case and tells them apart by the query.
	server := newFakeFunc(t, func(r *http.Request) reply {
		index, err := strconv.Atoi(r.URL.Query().Get("case"))
		if err != nil || index < 0 || index >= len(tests) {
			return reply{status: http.StatusTeapot, body: "a request of no test case: " + r.URL.RawQuery}
		}
		answer := reply{status: tests[index].status, body: bodies[index]}
		if location := tests[index].location; location != "" {
			answer.header = map[string]string{"Location": location}
		}
		return answer
	})
	for index, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := bodies[index]
			method := cmp.Or(tc.method, "GET")
			header := http.Header{}
			if tc.location != "" {
				header.Set("Location", tc.location)
			}
			c, _ := newTestClient(t, server.URL, func(c *Config) { c.MaxRetries, c.Workspace = 0, tc.workspace })
			_, err := c.do(t.Context(), request{
				method: method, path: "/api/2.0/mlflow/thing", query: url.Values{"case": {strconv.Itoa(index)}},
			})
			if err == nil {
				t.Fatal("do() = nil, want the error")
			}
			direct := newAPIError(method, "/api/2.0/mlflow/thing", &response{status: tc.status, header: header, body: []byte(body)})
			if tc.workspace == "" && direct.Error() != err.Error() {
				t.Errorf("the client changed the error of a request without a workspace:\n  %s\n  %s", direct, err)
			}
			// The helpers must see through wrapping, as the callers wrap.
			wrapped := fmt.Errorf("read the thing: %w", err)

			got := classesOf(wrapped)
			want := tc.wantClasses
			if len(want) == 1 && want[0] == classNone {
				want = nil
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("classes = %v, want %v", got, want)
			}
			apiErr, ok := errors.AsType[*APIError](wrapped)
			if !ok {
				t.Fatal("the error is not an *APIError")
			}
			if apiErr.Code != tc.wantCode || apiErr.Status != tc.status || apiErr.Method != method {
				t.Errorf("Method = %q, Code = %q, Status = %d; want %q, %q, %d",
					apiErr.Method, apiErr.Code, apiErr.Status, method, tc.wantCode, tc.status)
			}
			if err.Error() != tc.wantError {
				t.Errorf("Error() =\n  %s\nwant\n  %s", err.Error(), tc.wantError)
			}
		})
	}
}

func TestErrorMessageLeavesOutTheStatement(t *testing.T) {
	t.Parallel()
	body := testdata(t, "user-already-exists-3.14.0.json")
	if !strings.Contains(body, "scrypt:") {
		t.Fatal("the recorded answer no longer holds a password hash; the test proves nothing")
	}
	err := newAPIError("POST", "/api/2.0/mlflow/users/create", &response{
		status: 400, header: http.Header{}, body: []byte(body),
	})
	for _, leaked := range []string{"scrypt:", "[SQL", "[parameters", "INSERT INTO"} {
		if strings.Contains(err.Error(), leaked) || strings.Contains(err.Message, leaked) {
			t.Errorf("the error still carries %q: %s", leaked, err)
		}
	}
}

func TestErrorMessageIsCapped(t *testing.T) {
	t.Parallel()
	err := newAPIError("GET", "/x", &response{
		status: 500, header: http.Header{}, body: []byte(strings.Repeat("word \n\t", 1000)),
	})
	// The number is spelt out: compared with the constant, the test would
	// agree with whatever the constant became.
	if len(err.Message) != 300+len("...") || !strings.HasSuffix(err.Message, "...") {
		t.Errorf("a long body was not capped at 300 characters: %d", len(err.Message))
	}
	if strings.ContainsAny(err.Message, "\n\t") {
		t.Errorf("the message must be one line: %q", err.Message)
	}
}

func TestHelpersOnOtherErrors(t *testing.T) {
	t.Parallel()
	for _, err := range []error{nil, errors.New("plain"), &RequestError{Method: "GET", Path: "/x", Err: errors.New("down")}} {
		if got := classesOf(err); got != nil {
			t.Errorf("classes of %v = %v, want none", err, got)
		}
	}
}

func TestRequestErrorText(t *testing.T) {
	t.Parallel()
	cause := errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
	tests := []struct {
		method string
		want   string
	}{
		{"GET", "GET /api/x: no answer from the MLflow server: dial tcp 127.0.0.1:1: connect: connection refused"},
		{"POST", "POST /api/x: no answer from the MLflow server: dial tcp 127.0.0.1:1: connect: connection refused; " +
			"the server may have applied the request all the same"},
		{"DELETE", "DELETE /api/x: no answer from the MLflow server: dial tcp 127.0.0.1:1: connect: connection refused; " +
			"the server may have applied the request all the same"},
	}
	for _, tc := range tests {
		err := &RequestError{Method: tc.method, Path: "/api/x", Err: cause}
		if err.Error() != tc.want {
			t.Errorf("Error() = %q, want %q", err.Error(), tc.want)
		}
		if !errors.Is(err, cause) {
			t.Errorf("%s: the cause is not reachable through Unwrap", tc.method)
		}
	}
}
