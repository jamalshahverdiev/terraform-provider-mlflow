package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflogtest"
)

func TestRequestShape(t *testing.T) {
	t.Parallel()
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("ada:correct-horse-battery"))
	tests := []struct {
		name       string
		edit       func(*Config)
		prefix     string // appended to the server address as the tracking URI
		request    request
		wantPath   string
		wantQuery  string
		wantBody   string
		wantHeader map[string]string // an empty value means "must be absent"
	}{
		{
			name:      "GET with a query and nothing else",
			request:   request{method: "GET", path: "/api/2.0/mlflow/experiments/get", query: url.Values{"experiment_id": {"7"}}},
			wantPath:  "/api/2.0/mlflow/experiments/get",
			wantQuery: "experiment_id=7",
			wantHeader: map[string]string{
				"Accept": "application/json", "User-Agent": "terraform-provider-mlflow/test",
				"Authorization": "", "Content-Type": "", "X-Mlflow-Workspace": "",
			},
		},
		{
			name:       "POST with a JSON body",
			request:    request{method: "POST", path: "/api/2.0/mlflow/experiments/create", body: map[string]string{"name": "a b"}},
			wantPath:   "/api/2.0/mlflow/experiments/create",
			wantBody:   `{"name":"a b"}`,
			wantHeader: map[string]string{"Content-Type": "application/json"},
		},
		{
			name:       "query values are escaped",
			request:    request{method: "GET", path: "/api/2.0/mlflow/registered-models/get", query: url.Values{"name": {"a&b=c d"}}},
			wantPath:   "/api/2.0/mlflow/registered-models/get",
			wantQuery:  "name=a%26b%3Dc+d",
			wantHeader: map[string]string{},
		},
		{
			name:       "a trailing slash in the tracking URI",
			prefix:     "/",
			request:    request{method: "GET", path: "/version"},
			wantPath:   "/version",
			wantHeader: map[string]string{},
		},
		{
			name:       "a static prefix with trailing slashes",
			prefix:     "/mlflow//",
			request:    request{method: "GET", path: "/api/2.0/mlflow/experiments/get"},
			wantPath:   "/mlflow/api/2.0/mlflow/experiments/get",
			wantHeader: map[string]string{},
		},
		{
			name:       "Basic authentication",
			edit:       func(c *Config) { c.Username, c.Password = "ada", "correct-horse-battery" },
			request:    request{method: "GET", path: "/version"},
			wantPath:   "/version",
			wantHeader: map[string]string{"Authorization": basic},
		},
		{
			name:       "a Bearer token",
			edit:       func(c *Config) { c.Token = "tok-123" },
			request:    request{method: "GET", path: "/version"},
			wantPath:   "/version",
			wantHeader: map[string]string{"Authorization": "Bearer tok-123"},
		},
		{
			name: "Basic wins over a token, as in MLflow's client",
			edit: func(c *Config) {
				c.Username, c.Password, c.Token = "ada", "correct-horse-battery", "tok-123"
			},
			request:    request{method: "GET", path: "/version"},
			wantPath:   "/version",
			wantHeader: map[string]string{"Authorization": basic},
		},
		{
			name:       "extra headers",
			edit:       func(c *Config) { c.Headers = map[string]string{"X-Proxy-Key": "k1", "cookie": "a=b"} },
			request:    request{method: "GET", path: "/version"},
			wantPath:   "/version",
			wantHeader: map[string]string{"X-Proxy-Key": "k1", "Cookie": "a=b", "User-Agent": "terraform-provider-mlflow/test"},
		},
		{
			// A proxy may let only the agents through that it knows.
			name:       "a User-Agent among the extra headers replaces the provider's",
			edit:       func(c *Config) { c.Headers = map[string]string{"user-agent": "allowed-by-the-proxy/1"} },
			request:    request{method: "POST", path: "/x", body: map[string]int{"n": 1}},
			wantPath:   "/x",
			wantBody:   `{"n":1}`,
			wantHeader: map[string]string{"User-Agent": "allowed-by-the-proxy/1", "Accept": "application/json"},
		},
		{
			name:       "the workspace header",
			edit:       func(c *Config) { c.Workspace = "team-a" },
			request:    request{method: "GET", path: "/api/2.0/mlflow/experiments/get"},
			wantPath:   "/api/2.0/mlflow/experiments/get",
			wantHeader: map[string]string{"X-Mlflow-Workspace": "team-a"},
		},
		{
			name:       "no workspace header on a bare request",
			edit:       func(c *Config) { c.Workspace = "team-a" },
			request:    request{method: "GET", path: "/version", bare: true},
			wantPath:   "/version",
			wantHeader: map[string]string{"X-Mlflow-Workspace": ""},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := newFakeFunc(t, func(*http.Request) reply { return reply{status: 200, body: `{}`} })
			edits := []func(*Config){}
			if tc.edit != nil {
				edits = append(edits, tc.edit)
			}
			c, _ := newTestClient(t, server.URL+tc.prefix, edits...)
			if _, err := c.do(t.Context(), tc.request); err != nil {
				t.Fatalf("do() = %v", err)
			}
			requests := server.seenRequests()
			if len(requests) != 1 {
				t.Fatalf("the server saw %d requests, want 1", len(requests))
			}
			got := requests[0]
			if got.method != tc.request.method || got.path != tc.wantPath || got.query != tc.wantQuery {
				t.Errorf("request = %s %s?%s, want %s %s?%s",
					got.method, got.path, got.query, tc.request.method, tc.wantPath, tc.wantQuery)
			}
			if got.body != tc.wantBody {
				t.Errorf("body = %q, want %q", got.body, tc.wantBody)
			}
			for name, want := range tc.wantHeader {
				if values := got.header.Values(name); strings.Join(values, "|") != want {
					t.Errorf("header %s = %q, want %q", name, values, want)
				}
			}
		})
	}
}

// TestRetriesPerStatusAndMethod counts the requests the server sees. With
// four retries a repeated request arrives five times and a final one once.
func TestRetriesPerStatusAndMethod(t *testing.T) {
	t.Parallel()
	const once, repeated = 1, 1 + DefaultMaxRetries
	unavailable := testdata(t, "temporarily-unavailable.json")
	writes := []string{"POST", "PATCH", "PUT", "DELETE"}
	type testCase struct {
		method     string
		idempotent bool
		status     int
		body       string
		want       int
		// certain marks an answer that says for sure that a write was not
		// applied, although its status is one of those that leave it open.
		certain bool
	}
	tests := make([]testCase, 0, 128)
	for status, want := range map[int]int{
		429: repeated, 502: repeated, 503: repeated, 504: repeated,
		400: once, 401: once, 403: once, 404: once, 409: once, 500: once, 501: once,
	} {
		tests = append(tests, testCase{method: "GET", status: status, body: "busy", want: want})
	}
	tests = append(tests,
		testCase{method: "GET", status: 503, body: unavailable, want: repeated},
		// The one 503 that will not pass: the server runs without workspaces.
		testCase{method: "GET", status: 503, body: testdata(t, "workspaces-disabled.txt"), want: once},
		testCase{
			method: "DELETE", idempotent: true, status: 503, want: once, certain: true,
			body: testdata(t, "workspaces-disabled.txt"),
		},
		testCase{method: "GET", status: 500, body: testdata(t, "invalid-state.json"), want: once},
		testCase{method: "GET", status: 404, body: testdata(t, "not-found.json"), want: once},
	)
	for _, method := range writes {
		for _, idempotent := range []bool{false, true} {
			for status, want := range map[int]int{
				429: repeated,
				// A proxy lost the answer; MLflow may have applied the write.
				502: once, 504: once,
				// Not from MLflow, so nothing says what became of the write.
				503: once,
				400: once, 401: once, 403: once, 404: once, 409: once, 500: once, 501: once,
			} {
				tests = append(tests, testCase{method: method, idempotent: idempotent, status: status, body: "busy", want: want})
			}
			// MLflow's own 503: the auth app answers a create with it after
			// the object was stored, so only a write that may arrive twice
			// is sent again.
			afterUnavailable := once
			if idempotent {
				afterUnavailable = repeated
			}
			tests = append(tests,
				testCase{method: method, idempotent: idempotent, status: 503, body: unavailable, want: afterUnavailable},
				testCase{
					method: method, idempotent: idempotent, status: 503, want: once,
					body: `{"error_code": "INTERNAL_ERROR", "message": "x"}`,
				},
				testCase{method: method, idempotent: idempotent, status: 502, body: unavailable, want: once},
				testCase{method: method, idempotent: idempotent, status: 504, body: unavailable, want: once},
				testCase{method: method, idempotent: idempotent, status: 500, body: unavailable, want: once},
				testCase{method: method, idempotent: idempotent, status: 500, body: testdata(t, "invalid-state.json"), want: once},
				testCase{method: method, idempotent: idempotent, status: 500, body: testdata(t, "feature-disabled.json"), want: once},
				testCase{method: method, idempotent: idempotent, status: 400, body: testdata(t, "already-exists.json"), want: once},
				testCase{
					method: method, idempotent: idempotent, status: 429, want: repeated,
					body: `{"error_code": "REQUEST_LIMIT_EXCEEDED", "message": "slow down"}`,
				},
			)
		}
	}
	// One server for all cases, which tells them apart by the query: a
	// server for each would take a port for each, and a run repeated many
	// times would use the ports up.
	server := newFakeFunc(t, func(r *http.Request) reply {
		index, err := strconv.Atoi(r.URL.Query().Get("case"))
		if err != nil || index < 0 || index >= len(tests) {
			return reply{status: http.StatusTeapot, body: "a request of no test case: " + r.URL.RawQuery}
		}
		return reply{status: tests[index].status, body: tests[index].body}
	})
	for index, tc := range tests {
		name := fmt.Sprintf("%s idempotent=%t %d %.24s", tc.method, tc.idempotent, tc.status, tc.body)
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, pauses := newTestClient(t, server.URL)
			query := url.Values{"case": {strconv.Itoa(index)}}
			_, err := c.do(t.Context(), request{
				method: tc.method, path: "/api/2.0/mlflow/thing", query: query, idempotent: tc.idempotent,
			})

			apiErr, ok := errors.AsType[*APIError](err)
			if !ok || apiErr.Status != tc.status {
				t.Fatalf("do() = %v, want an APIError with status %d", err, tc.status)
			}
			if got := server.countQuery(query.Encode()); got != tc.want {
				t.Errorf("the server saw %d requests, want %d", got, tc.want)
			}
			if got := len(pauses.all()); got != tc.want-1 {
				t.Errorf("the client paused %d times, want %d", got, tc.want-1)
			}
			if gaveUp := strings.Contains(err.Error(), "(after 5 attempts)"); gaveUp != (tc.want == repeated) {
				t.Errorf("error says it gave up: %t, want %t: %v", gaveUp, tc.want == repeated, err)
			}
			// What a write was answered with decides whether the caller has
			// to look for the object before it reports a failure.
			unknownFate := tc.method != "GET" && !tc.certain && (tc.status == 502 || tc.status == 503 || tc.status == 504)
			if got := IsAmbiguousWrite(err); got != unknownFate {
				t.Errorf("IsAmbiguousWrite() = %t, want %t: %v", got, unknownFate, err)
			}
			if says := strings.Contains(err.Error(), "the server may have applied the request all the same"); says != unknownFate {
				t.Errorf("error says the write may have been applied: %t, want %t: %v", says, unknownFate, err)
			}
		})
	}
}

// TestCreateAnsweredWithTemporarilyUnavailable replays what the basic-auth
// app of a real server answered to POST experiments/create while its user
// database was locked: a 503 from MLflow itself, for an experiment that
// existed afterwards. A create must not be sent again after it, or it is
// told that its own object already exists; a delete may.
func TestCreateAnsweredWithTemporarilyUnavailable(t *testing.T) {
	t.Parallel()
	recorded := testdata(t, "temporarily-unavailable.json")
	if !strings.Contains(recorded, `"TEMPORARILY_UNAVAILABLE"`) || !strings.Contains(recorded, "[SQL:") {
		t.Fatal("the recorded answer is not the 503 with its statement any more; the test proves nothing")
	}
	routes := authServer(t)
	routes["POST /api/2.0/mlflow/users/create"] = reply{status: 503, body: recorded}
	routes["DELETE /api/2.0/mlflow/users/delete"] = reply{status: 503, body: recorded}
	server := newFake(t, routes)
	c, pauses := newTestClient(t, server.URL)

	_, err := c.CreateUser(t.Context(), "bob", "a-long-password-1")
	want := "POST /api/2.0/mlflow/users/create: HTTP 503 TEMPORARILY_UNAVAILABLE: " +
		"(sqlite3.OperationalError) database is locked; the server may have applied the request all the same"
	if err == nil || err.Error() != want {
		t.Errorf("CreateUser() = %v\nwant %s", err, want)
	}
	if !IsAmbiguousWrite(err) {
		t.Errorf("IsAmbiguousWrite(%v) = false; the caller would not look for the object", err)
	}
	if got := server.count("POST", "/api/2.0/mlflow/users/create"); got != 1 {
		t.Errorf("the create was sent %d times, want once", got)
	}
	if got := len(pauses.all()); got != 0 {
		t.Errorf("the client paused %d times before a retry it must not make", got)
	}

	err = c.DeleteUser(t.Context(), "bob")
	if !IsAmbiguousWrite(err) || !strings.Contains(err.Error(), "(after 5 attempts)") {
		t.Errorf("DeleteUser() = %v, want the 503 after every retry", err)
	}
	if got := server.count("DELETE", "/api/2.0/mlflow/users/delete"); got != 1+DefaultMaxRetries {
		t.Errorf("the delete was sent %d times, want %d", got, 1+DefaultMaxRetries)
	}
}

func TestRetryEndsWithTheFirstSuccess(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"GET", "POST"} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			calls := 0
			server := newFakeFunc(t, func(*http.Request) reply {
				calls++
				if calls < 3 {
					return reply{status: 429, body: "slow down"}
				}
				return reply{status: 200, body: `{"ok": true}`}
			})
			c, pauses := newTestClient(t, server.URL)
			answer, err := c.do(t.Context(), request{method: method, path: "/x", body: map[string]int{"n": 1}})
			if err != nil {
				t.Fatalf("do() = %v", err)
			}
			if string(answer.body) != `{"ok": true}` {
				t.Errorf("body = %s", answer.body)
			}
			requests := server.seenRequests()
			if len(requests) != 3 || len(pauses.all()) != 2 {
				t.Fatalf("requests = %d, pauses = %d; want 3 and 2", len(requests), len(pauses.all()))
			}
			// The body has to be sent again in full with every attempt.
			for i, sent := range requests {
				if sent.body != `{"n":1}` {
					t.Errorf("attempt %d carried the body %q", i+1, sent.body)
				}
			}
		})
	}
}

func TestMaxRetriesZeroSendsOnce(t *testing.T) {
	t.Parallel()
	server := newFakeFunc(t, func(*http.Request) reply { return reply{status: 503, body: "busy"} })
	c, pauses := newTestClient(t, server.URL, func(c *Config) { c.MaxRetries = 0 })
	_, err := c.do(t.Context(), request{method: "GET", path: "/x"})
	if err == nil || len(server.seenRequests()) != 1 || len(pauses.all()) != 0 {
		t.Fatalf("err = %v, requests = %d, pauses = %d; want an error, 1 and 0",
			err, len(server.seenRequests()), len(pauses.all()))
	}
	// One attempt is not worth counting, and "after 1 attempts" reads as if
	// something had been tried again.
	if want := "GET /x: HTTP 503, and the body is not an MLflow error: busy"; err.Error() != want {
		t.Errorf("Error() = %q, want %q", err.Error(), want)
	}
}

// nothingListens is an address that refuses every connection: a port only
// root can bind. A test server that was started and closed will not do,
// because the kernel hands its port to the next server a parallel test
// starts, and the "dead" address then answers.
const nothingListens = "http://127.0.0.1:1"

func TestConnectionErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		method     string
		wantPauses int
		wantText   string
	}{
		{method: "GET", wantPauses: DefaultMaxRetries, wantText: "(after 5 attempts)"},
		{method: "POST", wantPauses: 0, wantText: "the server may have applied the request all the same"},
		{method: "PATCH", wantPauses: 0, wantText: "the server may have applied the request all the same"},
		{method: "PUT", wantPauses: 0, wantText: "the server may have applied the request all the same"},
		{method: "DELETE", wantPauses: 0, wantText: "the server may have applied the request all the same"},
	}
	for _, tc := range tests {
		t.Run(tc.method, func(t *testing.T) {
			t.Parallel()
			c, pauses := newTestClient(t, nothingListens)
			_, err := c.do(t.Context(), request{
				method: tc.method, path: "/api/2.0/mlflow/thing", query: url.Values{"filter": {"QUERY-MARKER"}},
				idempotent: true,
			})
			requestErr, ok := errors.AsType[*RequestError](err)
			if !ok {
				t.Fatalf("do() = %v, want a RequestError", err)
			}
			if requestErr.Method != tc.method || requestErr.Path != "/api/2.0/mlflow/thing" {
				t.Errorf("the error names %s %s", requestErr.Method, requestErr.Path)
			}
			if got := len(pauses.all()); got != tc.wantPauses {
				t.Errorf("the client paused %d times, want %d", got, tc.wantPauses)
			}
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("error = %q, want it to contain %q", err, tc.wantText)
			}
			if !strings.Contains(err.Error(), "no answer from the MLflow server: dial tcp 127.0.0.1:1:") {
				t.Errorf("error = %q", err)
			}
			// net/http wraps the cause with the method and the whole URL.
			// The client names method and path itself and leaves the query
			// out, which may carry a name or a filter the user typed.
			for _, unwanted := range []string{"QUERY-MARKER", "?", "http://"} {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("error = %q, which must not contain %q", err, unwanted)
				}
			}
			if IsAmbiguousWrite(err) != (tc.method != "GET") {
				t.Errorf("IsAmbiguousWrite() = %t for a %s that got no answer", IsAmbiguousWrite(err), tc.method)
			}
		})
	}
}

// TestTimeouts counts the attempts on the client's side. What the server
// saw cannot be counted: on a busy machine the client gives up on an
// attempt before the server has taken the request off the wire.
func TestTimeouts(t *testing.T) {
	t.Parallel()
	const retries = 2
	tests := []struct {
		method     string
		idempotent bool
		wantPauses int
		wantGaveUp bool
	}{
		{method: "GET", wantPauses: retries, wantGaveUp: true},
		{method: "POST"},
		{method: "DELETE", idempotent: true},
	}
	for _, tc := range tests {
		t.Run(tc.method, func(t *testing.T) {
			t.Parallel()
			release := make(chan struct{})
			server := newFakeFunc(t, func(*http.Request) reply {
				<-release
				return reply{status: 200, body: `{}`}
			})
			// Registered after the server, so it runs first and lets the
			// handlers return before the server waits for them.
			t.Cleanup(func() { close(release) })
			c, pauses := newTestClient(t, server.URL, func(c *Config) {
				c.RequestTimeout, c.MaxRetries = 50*time.Millisecond, retries
			})
			_, err := c.do(t.Context(), request{method: tc.method, path: "/slow", idempotent: tc.idempotent})
			if _, ok := errors.AsType[*RequestError](err); !ok {
				t.Fatalf("do() = %v, want a RequestError", err)
			}
			if !strings.Contains(err.Error(), "Client.Timeout") {
				t.Errorf("error = %q, want it to name the timeout", err)
			}
			if got := len(pauses.all()); got != tc.wantPauses {
				t.Errorf("the client paused for a retry %d times, want %d", got, tc.wantPauses)
			}
			if gaveUp := strings.Contains(err.Error(), "(after 3 attempts)"); gaveUp != tc.wantGaveUp {
				t.Errorf("error says it gave up after three attempts: %t, want %t: %v", gaveUp, tc.wantGaveUp, err)
			}
			if got := len(server.seenRequests()); got > 1+tc.wantPauses {
				t.Errorf("the server saw %d requests, more than the %d attempts", got, 1+tc.wantPauses)
			}
		})
	}
}

// TestAnswerBreaksOff: the status arrived and the body did not. For a read
// that is a failure that may pass; for a write it is an answer that was
// lost after the server acted.
func TestAnswerBreaksOff(t *testing.T) {
	t.Parallel()
	tests := []struct {
		method       string
		wantRequests int
	}{
		{method: "GET", wantRequests: 1 + DefaultMaxRetries},
		{method: "POST", wantRequests: 1},
	}
	for _, tc := range tests {
		t.Run(tc.method, func(t *testing.T) {
			t.Parallel()
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests++
				w.Header().Set("Content-Length", "1000")
				_, _ = w.Write([]byte(`{"experiment_id": "1`))
				// Returning with less written than announced makes the
				// server drop the connection.
			}))
			t.Cleanup(server.Close)
			c, _ := newTestClient(t, server.URL)
			_, err := c.do(t.Context(), request{method: tc.method, path: "/x"})
			if _, ok := errors.AsType[*RequestError](err); !ok || !strings.Contains(err.Error(), "read the answer") {
				t.Fatalf("do() = %v, want a RequestError about reading the answer", err)
			}
			if requests != tc.wantRequests {
				t.Errorf("the server saw %d requests, want %d", requests, tc.wantRequests)
			}
			if applied := strings.Contains(err.Error(), "may have applied"); applied != (tc.method != "GET") {
				t.Errorf("error = %q", err)
			}
		})
	}
}

func TestBackoff(t *testing.T) {
	t.Parallel()
	server := newFakeFunc(t, func(*http.Request) reply { return reply{status: 503, body: "busy"} })

	t.Run("doubles up to the cap", func(t *testing.T) {
		t.Parallel()
		c, pauses := newTestClient(t, server.URL, func(c *Config) { c.MaxRetries = 8 })
		c.retry.jitter = func(wait time.Duration) time.Duration { return wait }
		if _, err := c.do(t.Context(), request{method: "GET", path: "/x"}); err == nil {
			t.Fatal("do() = nil, want an error")
		}
		want := []time.Duration{
			500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second,
			10 * time.Second, 10 * time.Second, 10 * time.Second,
		}
		if got := pauses.all(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("pauses = %v, want %v", got, want)
		}
	})

	t.Run("jitter stays between half and all of the backoff", func(t *testing.T) {
		t.Parallel()
		different := map[time.Duration]bool{}
		for range 200 {
			wait := jitter(8 * time.Second)
			if wait < 4*time.Second || wait > 8*time.Second {
				t.Fatalf("jitter(8s) = %s", wait)
			}
			different[wait] = true
		}
		if len(different) < 100 {
			t.Errorf("200 draws gave only %d different waits; that is not jitter", len(different))
		}
	})

	t.Run("a large retry number does not overflow", func(t *testing.T) {
		t.Parallel()
		policy := retryPolicy{base: backoffBase, jitter: func(wait time.Duration) time.Duration { return wait }}
		for _, retry := range []int{5, 6, 40, 63, 64, 1000} {
			if got := policy.wait(retry, nil); got != backoffCap {
				t.Errorf("wait(%d) = %s, want the cap %s", retry, got, backoffCap)
			}
		}
	})

	t.Run("the pause is what the jitter makes of the backoff", func(t *testing.T) {
		t.Parallel()
		var asked []time.Duration
		policy := retryPolicy{base: backoffBase, jitter: func(wait time.Duration) time.Duration {
			asked = append(asked, wait)
			return wait / 4
		}}
		if got, want := policy.wait(2, nil), 500*time.Millisecond; got != want {
			t.Errorf("wait(2) = %s, want %s: a quarter of the backoff of two seconds", got, want)
		}
		if fmt.Sprint(asked) != fmt.Sprint([]time.Duration{2 * time.Second}) {
			t.Errorf("the jitter was asked about %v, want the backoff of 2s once", asked)
		}
	})
}

// TestTheRealPolicyWaits runs a retry with the sleep and the jitter New
// installs; every other test replaces the sleep to count the pauses. Only
// the first pause is shortened, so that the test takes milliseconds.
func TestTheRealPolicyWaits(t *testing.T) {
	t.Parallel()
	const base = 200 * time.Millisecond
	var (
		mu       sync.Mutex
		arrivals []time.Time
	)
	server := newFakeFunc(t, func(*http.Request) reply {
		mu.Lock()
		defer mu.Unlock()
		arrivals = append(arrivals, time.Now())
		if len(arrivals) == 1 {
			return reply{status: 503, body: "busy"}
		}
		return reply{status: 200, body: `{}`}
	})
	c, err := New(Config{TrackingURI: server.URL, MaxRetries: 1})
	if err != nil {
		t.Fatal(err)
	}
	c.retry.base = base
	if _, err := c.do(t.Context(), request{method: "GET", path: "/x"}); err != nil {
		t.Fatalf("do() = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(arrivals) != 2 {
		t.Fatalf("the server saw %d requests, want 2", len(arrivals))
	}
	// The jitter picks between half and all of the backoff. Only the lower
	// bound is checked: a busy machine can make any pause longer.
	if pause := arrivals[1].Sub(arrivals[0]); pause < base/2 {
		t.Errorf("the retry came %s after the first attempt, want at least %s", pause, base/2)
	}
}

func TestRetryAfter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		header string
		// date, when set, makes the header a date this far from the moment
		// the server answers. A date written when the table is built is old
		// by the time a parallel subtest runs, by seconds on a busy machine.
		date   time.Duration
		want   time.Duration // the first pause, with the jitter switched off
		within time.Duration // tolerance, for the date form
	}{
		{name: "no header", header: "", want: 500 * time.Millisecond},
		{name: "seconds", header: "7", want: 7 * time.Second},
		{name: "less than the backoff", header: "0", want: 500 * time.Millisecond},
		{name: "capped", header: "3600", want: 60 * time.Second},
		{name: "not a number", header: "soon", want: 500 * time.Millisecond},
		{name: "negative", header: "-5", want: 500 * time.Millisecond},
		// A date has no fractions of a second, so the pause is up to a
		// second short of the distance.
		{name: "a date", date: 20 * time.Second, want: 20 * time.Second, within: 3 * time.Second},
		{name: "a date in the past", date: -time.Hour, want: 500 * time.Millisecond},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := newFakeFunc(t, func(*http.Request) reply {
				header := tc.header
				if tc.date != 0 {
					header = time.Now().Add(tc.date).UTC().Format(http.TimeFormat)
				}
				return reply{status: 429, body: "slow down", header: map[string]string{"Retry-After": header}}
			})
			c, pauses := newTestClient(t, server.URL, func(c *Config) { c.MaxRetries = 1 })
			c.retry.jitter = func(wait time.Duration) time.Duration { return wait }
			if _, err := c.do(t.Context(), request{method: "POST", path: "/x"}); err == nil {
				t.Fatal("do() = nil, want an error")
			}
			got := pauses.all()
			if len(got) != 1 {
				t.Fatalf("pauses = %v, want one", got)
			}
			if difference := (got[0] - tc.want).Abs(); difference > tc.within {
				t.Errorf("pause = %s, want %s (within %s)", got[0], tc.want, tc.within)
			}
		})
	}
}

func TestCancelStopsTheRetries(t *testing.T) {
	t.Parallel()
	server := newFakeFunc(t, func(*http.Request) reply { return reply{status: 503, body: "busy"} })

	t.Run("while waiting", func(t *testing.T) {
		t.Parallel()
		c, _ := newTestClient(t, server.URL)
		ctx, cancel := context.WithCancel(t.Context())
		// A pause far longer than any delay of a busy machine, so that the
		// time the call takes tells a pause that was cut short from one that
		// was sat out.
		const pause = time.Minute
		c.retry.sleep = func(ctx context.Context, _ time.Duration) error {
			cancel()
			return sleep(ctx, pause)
		}
		started := time.Now()
		_, err := c.do(ctx, request{method: "GET", path: "/cancel-while-waiting"})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("do() = %v, want context.Canceled", err)
		}
		if _, ok := errors.AsType[*APIError](err); !ok {
			t.Errorf("the error lost the answer that was being retried: %v", err)
		}
		if got := server.count("GET", "/cancel-while-waiting"); got != 1 {
			t.Errorf("the server saw %d requests, want 1", got)
		}
		if elapsed := time.Since(started); elapsed > pause/2 {
			t.Errorf("do() returned after %s; it sat out the pause instead of stopping", elapsed)
		}
	})

	t.Run("before the request", func(t *testing.T) {
		t.Parallel()
		c, pauses := newTestClient(t, server.URL)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := c.do(ctx, request{method: "GET", path: "/cancelled-before"})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("do() = %v, want context.Canceled", err)
		}
		if len(pauses.all()) != 0 || server.count("GET", "/cancelled-before") != 0 {
			t.Errorf("a cancelled call paused %d times and sent %d requests",
				len(pauses.all()), server.count("GET", "/cancelled-before"))
		}
	})
}

func TestSleep(t *testing.T) {
	t.Parallel()
	started := time.Now()
	if err := sleep(t.Context(), 30*time.Millisecond); err != nil {
		t.Fatalf("sleep() = %v", err)
	}
	if elapsed := time.Since(started); elapsed < 30*time.Millisecond {
		t.Errorf("sleep(30ms) returned after %s", elapsed)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("sleep() on a cancelled context = %v", err)
	}
}

func TestRedirects(t *testing.T) {
	t.Parallel()
	elsewhere := newFakeFunc(t, func(*http.Request) reply { return reply{status: 200, body: "3.18.1"} })

	for _, status := range []int{301, 302, 303, 307, 308} {
		t.Run(fmt.Sprintf("%d to another host is not followed", status), func(t *testing.T) {
			t.Parallel()
			server := newFakeFunc(t, func(*http.Request) reply {
				return reply{status: status, header: map[string]string{"Location": elsewhere.URL + "/login"}}
			})
			c, _ := newTestClient(t, server.URL, func(c *Config) {
				c.Headers = map[string]string{"X-Proxy-Key": "k1"}
			})
			_, err := c.do(t.Context(), request{method: "GET", path: "/version"})
			if !IsRedirect(err) || IsNotMLflow(err) {
				t.Fatalf("do() = %v, want a redirect error and no other class", err)
			}
			want := fmt.Sprintf("GET /version: HTTP %d, a redirect to %s/login that was not followed", status, elsewhere.URL)
			if err.Error() != want {
				t.Errorf("Error() = %q, want %q", err.Error(), want)
			}
			if got := len(elsewhere.seenRequests()); got != 0 {
				t.Errorf("the other host saw %d requests, and with them the extra headers", got)
			}
		})
	}

	t.Run("a read on the same host is followed", func(t *testing.T) {
		t.Parallel()
		for _, status := range []int{301, 302, 303, 307, 308} {
			server := newFakeFunc(t, func(r *http.Request) reply {
				if r.URL.Path == "/old" {
					return reply{status: status, header: map[string]string{"Location": "/new"}}
				}
				return reply{status: 200, body: `{"moved": true}`}
			})
			c, _ := newTestClient(t, server.URL)
			answer, err := c.do(t.Context(), request{method: "GET", path: "/old"})
			if err != nil {
				t.Fatalf("%d: do() = %v", status, err)
			}
			if string(answer.body) != `{"moved": true}` {
				t.Errorf("%d: body = %s, want the answer of the new place", status, answer.body)
			}
		}
	})

	// net/http answers 301, 302 and 303 by sending a GET without a body to
	// the new place, whatever the request was. On a path that also serves
	// GET the write would look done without having happened.
	for _, method := range []string{"POST", "PATCH", "DELETE"} {
		for _, status := range []int{301, 302, 303} {
			t.Run(fmt.Sprintf("a %s is not turned into a read by a %d", method, status), func(t *testing.T) {
				t.Parallel()
				server := newFakeFunc(t, func(r *http.Request) reply {
					if r.URL.Path == "/old/thing" {
						return reply{status: status, header: map[string]string{"Location": "/api/thing"}}
					}
					return reply{status: 200, body: `{"thing": {"name": "from a GET"}}`}
				})
				c, _ := newTestClient(t, server.URL)
				_, err := c.do(t.Context(), request{method: method, path: "/old/thing", body: map[string]string{"name": "x"}})
				if !IsRedirect(err) {
					t.Fatalf("do() = %v, want the redirect as the error", err)
				}
				want := fmt.Sprintf("%s /old/thing: HTTP %d, a redirect to /api/thing that was not followed; the provider "+
					"does not send a write on to another address: if the server has moved, for example from http to "+
					"https, set tracking_uri to the new address", method, status)
				if err.Error() != want {
					t.Errorf("Error() = %q\nwant %q", err.Error(), want)
				}
				requests := server.seenRequests()
				if len(requests) != 1 || requests[0].method != method {
					t.Errorf("the server saw %+v, want the %s alone", requests, method)
				}
			})
		}
		// 307 and 308 keep the method and the body, so nothing is lost.
		for _, status := range []int{307, 308} {
			t.Run(fmt.Sprintf("a %s follows a %d with its body", method, status), func(t *testing.T) {
				t.Parallel()
				server := newFakeFunc(t, func(r *http.Request) reply {
					if r.URL.Path == "/old/thing" {
						return reply{status: status, header: map[string]string{"Location": "/api/thing"}}
					}
					return reply{status: 200, body: `{}`}
				})
				c, _ := newTestClient(t, server.URL)
				if _, err := c.do(t.Context(), request{method: method, path: "/old/thing", body: map[string]string{"name": "x"}}); err != nil {
					t.Fatalf("do() = %v", err)
				}
				requests := server.seenRequests()
				if len(requests) != 2 {
					t.Fatalf("the server saw %d requests, want 2", len(requests))
				}
				if last := requests[1]; last.method != method || last.path != "/api/thing" || last.body != `{"name":"x"}` {
					t.Errorf("the redirected request = %s %s with the body %q", last.method, last.path, last.body)
				}
			})
		}
	}

	t.Run("a loop ends", func(t *testing.T) {
		t.Parallel()
		server := newFakeFunc(t, func(*http.Request) reply {
			return reply{status: 302, header: map[string]string{"Location": "/again"}}
		})
		c, _ := newTestClient(t, server.URL, func(c *Config) { c.MaxRetries = 0 })
		_, err := c.do(t.Context(), request{method: "GET", path: "/again"})
		if err == nil || !strings.Contains(err.Error(), "stopped after 10 redirects") {
			t.Fatalf("do() = %v", err)
		}
		if got := len(server.seenRequests()); got != maxRedirects {
			t.Errorf("the server saw %d requests, want %d", got, maxRedirects)
		}
	})
}

// A search is a POST as well, and a redirect would lose its body in the
// same way, so it is not followed either. But it is no write, and its error
// does not speak of one.
func TestARedirectedSearchIsNoWrite(t *testing.T) {
	t.Parallel()
	server := newFakeFunc(t, func(r *http.Request) reply {
		if r.URL.Path == "/old/search" {
			return reply{status: 302, header: map[string]string{"Location": "/api/search"}}
		}
		return reply{status: 200, body: `{}`}
	})
	c, _ := newTestClient(t, server.URL)
	_, err := c.do(t.Context(), request{
		method: "POST", path: "/old/search", body: map[string]int{"max_results": 1}, reads: true,
	})
	if !IsRedirect(err) || IsAmbiguousWrite(err) {
		t.Fatalf("do() = %v, want the redirect as the error, and no write whose fate is open", err)
	}
	if want := "POST /old/search: HTTP 302, a redirect to /api/search that was not followed"; err.Error() != want {
		t.Errorf("Error() = %q\nwant %q", err.Error(), want)
	}
	if requests := server.seenRequests(); len(requests) != 1 || requests[0].method != "POST" {
		t.Errorf("the server saw %+v, want the POST alone", requests)
	}
}

func TestCheckRedirect(t *testing.T) {
	t.Parallel()
	tests := []struct {
		method, from string
		next, to     string
		follow       bool
	}{
		{"GET", "http://mlflow.example/version", "GET", "http://mlflow.example/v", true},
		{"GET", "http://mlflow.example/version", "GET", "https://mlflow.example/version", true},
		{"GET", "https://mlflow.example/version", "GET", "https://mlflow.example/other", true},
		{"GET", "https://mlflow.example/version", "GET", "http://mlflow.example/version", false},
		{"GET", "https://mlflow.example/version", "GET", "https://login.example/oauth", false},
		{"GET", "http://mlflow.example/version", "GET", "http://mlflow.example:8080/version", false},
		{"GET", "http://mlflow.example/version", "GET", "http://MLFLOW.example/version", false},
		{"POST", "http://mlflow.example/create", "POST", "https://mlflow.example/create", true},
		{"POST", "http://mlflow.example/create", "GET", "https://mlflow.example/create", false},
		{"DELETE", "https://mlflow.example/thing", "GET", "https://mlflow.example/thing/", false},
		{"PATCH", "https://mlflow.example/thing", "PATCH", "https://other.example/thing", false},
	}
	for _, tc := range tests {
		first, _ := http.NewRequest(tc.method, tc.from, nil)
		next, _ := http.NewRequest(tc.next, tc.to, nil)
		err := checkRedirect(next, []*http.Request{first})
		if followed := err == nil; followed != tc.follow {
			t.Errorf("%s %s -> %s %s: followed = %t, want %t", tc.method, tc.from, tc.next, tc.to, followed, tc.follow)
		}
		if err != nil && !errors.Is(err, http.ErrUseLastResponse) {
			t.Errorf("%s -> %s: error = %v, want the redirect handed back as the answer", tc.from, tc.to, err)
		}
	}
}

func TestResponseSizeCap(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		size    int
		wantErr bool
	}{
		{name: "at the cap", size: maxResponseBytes},
		{name: "one byte over", size: maxResponseBytes + 1, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := strings.Repeat("a", tc.size)
			server := newFakeFunc(t, func(*http.Request) reply { return reply{status: 200, body: body} })
			c, pauses := newTestClient(t, server.URL)
			answer, err := c.do(t.Context(), request{method: "GET", path: "/big"})
			if !tc.wantErr {
				if err != nil || len(answer.body) != tc.size {
					t.Fatalf("do() = %v, want the whole body", err)
				}
				return
			}
			if !errors.Is(err, errTooLarge) || !strings.Contains(err.Error(), "larger than 8 MiB") {
				t.Fatalf("do() = %v, want the size error", err)
			}
			// The same answer would come again, so it is not asked again.
			if len(server.seenRequests()) != 1 || len(pauses.all()) != 0 {
				t.Errorf("requests = %d, pauses = %d; want 1 and 0", len(server.seenRequests()), len(pauses.all()))
			}
		})
	}

	// The cap is on what the client reads, not on what it accepts after
	// reading: this server never finishes its answer. It sends four times
	// the cap and then holds the connection open. A client that stops
	// reading at the cap reports the size at once; one that reads on waits
	// for the rest until its timeout and reports that instead.
	t.Run("an answer that never ends", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			chunk := bytes.Repeat([]byte("a"), 1<<20)
			for range 4 * maxResponseBytes >> 20 {
				if _, err := w.Write(chunk); err != nil {
					return
				}
			}
			w.(http.Flusher).Flush()
			<-release
		}))
		t.Cleanup(server.Close)
		t.Cleanup(func() { close(release) })

		c, pauses := newTestClient(t, server.URL, func(c *Config) { c.RequestTimeout = 3 * time.Second })
		_, err := c.do(t.Context(), request{method: "GET", path: "/endless"})
		if !errors.Is(err, errTooLarge) {
			t.Fatalf("do() = %v, want the size error: the client read past the cap", err)
		}
		if len(pauses.all()) != 0 {
			t.Errorf("the client paused %d times to ask for the same answer again", len(pauses.all()))
		}
	})
}

func TestCallDecodesAndReportsWhatItCannotRead(t *testing.T) {
	t.Parallel()
	routes := plainServer(t)
	routes["GET /api/2.0/mlflow/good"] = reply{status: 200, body: `{"n": "42"}`}
	routes["GET /api/2.0/mlflow/bad"] = reply{status: 200, body: `{"n": `}
	server := newFake(t, routes)
	c, _ := newTestClient(t, server.URL)

	var out struct {
		N Int64 `json:"n"`
	}
	if err := c.call(t.Context(), request{method: "GET", path: "/api/2.0/mlflow/good"}, &out); err != nil || out.N != 42 {
		t.Fatalf("call() = %v, n = %d", err, out.N)
	}
	err := c.call(t.Context(), request{method: "GET", path: "/api/2.0/mlflow/bad"}, &out)
	if err == nil || !strings.Contains(err.Error(), "GET /api/2.0/mlflow/bad: the answer is not the JSON MLflow sends") {
		t.Errorf("call() = %v", err)
	}
	if err := c.call(t.Context(), request{method: "GET", path: "/api/2.0/mlflow/bad"}, nil); err != nil {
		t.Errorf("call() without a target must not read the body: %v", err)
	}
}

// A success that is not in MLflow's words does not tell whether MLflow got
// the request. For a write that is the same as an answer that was lost; a
// search changes nothing, whatever its method.
func TestAnUnreadableAnswerToAWriteIsAmbiguous(t *testing.T) {
	t.Parallel()
	routes := plainServer(t)
	for _, method := range []string{"GET", "POST"} {
		routes[method+" /api/2.0/mlflow/thing"] = reply{status: 200, body: "<html><title>Sign in</title></html>"}
	}
	server := newFake(t, routes)
	c, _ := newTestClient(t, server.URL)
	for _, tc := range []struct {
		name string
		sent request
		want bool
	}{
		{name: "a read", sent: request{method: "GET"}},
		{name: "a search", sent: request{method: "POST", reads: true}},
		{name: "a write", sent: request{method: "POST"}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.sent.path = "/api/2.0/mlflow/thing"
			before := server.count(tc.sent.method, tc.sent.path)
			err := c.call(t.Context(), tc.sent, &struct{}{})
			if _, ok := errors.AsType[*json.SyntaxError](err); !ok {
				t.Fatalf("call() = %v, want the error of the JSON below it", err)
			}
			if got := IsAmbiguousWrite(err); got != tc.want {
				t.Errorf("IsAmbiguousWrite(%v) = %t, want %t", err, got, tc.want)
			}
			if said := strings.Contains(err.Error(), "may have applied"); said != tc.want {
				t.Errorf("the error says that the request may have been applied: %t; %v", said, err)
			}
			if got := server.count(tc.sent.method, tc.sent.path) - before; got != 1 {
				t.Errorf("the request was sent %d times, want once", got)
			}
		})
	}
}

func TestEncodeError(t *testing.T) {
	t.Parallel()
	server := newFake(t, nil)
	c, _ := newTestClient(t, server.URL)
	_, err := c.do(t.Context(), request{method: "POST", path: "/x", body: make(chan int)})
	if err == nil || !strings.Contains(err.Error(), "POST /x: encode the request") {
		t.Errorf("do() = %v", err)
	}
	if len(server.seenRequests()) != 0 {
		t.Error("a request that cannot be encoded was sent")
	}
}

// TestLogHoldsNoSecret sends every kind of secret the client handles and
// reads back what it logged at the most verbose level.
func TestLogHoldsNoSecret(t *testing.T) {
	t.Parallel()
	const marker = "SECRET-MARKER"
	calls := 0
	server := newFakeFunc(t, func(*http.Request) reply {
		calls++
		if calls == 1 {
			return reply{status: 429, body: `{"error_code": "REQUEST_LIMIT_EXCEEDED", "message": "` + marker + `-answer"}`}
		}
		return reply{status: 200, body: `{"password": "` + marker + `-answer"}`}
	})
	c, _ := newTestClient(t, server.URL, func(c *Config) {
		c.Username, c.Password = "ada", marker+"-password"
		c.Headers = map[string]string{"X-Proxy-Key": marker + "-header"}
		c.Workspace = "team-a"
	})

	var output bytes.Buffer
	ctx := tflogtest.RootLogger(t.Context(), &output)
	_, err := c.do(ctx, request{
		method: "POST",
		path:   "/api/2.0/mlflow/users/create",
		query:  url.Values{"q": {marker + "-query"}},
		body:   map[string]string{"password": marker + "-body"},
	})
	if err != nil {
		t.Fatalf("do() = %v", err)
	}
	// And a request that gets no answer.
	down, _ := newTestClient(t, nothingListens, func(c *Config) { c.Token = marker + "-token" })
	if _, err := down.do(ctx, request{method: "POST", path: "/gone", body: marker}); err == nil {
		t.Fatal("do() against an address where nothing listens = nil")
	}

	if strings.Contains(output.String(), marker) {
		t.Fatalf("the log holds a secret:\n%s", output.String())
	}
	entries, err := tflogtest.MultilineJSONDecode(&output)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("the log has %d entries, want 3 (two attempts and a failure):\n%v", len(entries), entries)
	}
	allowed := map[string]bool{
		"@level": true, "@message": true, "@module": true,
		"method": true, "path": true, "status": true, "attempt": true, "duration_ms": true,
	}
	for _, entry := range entries {
		for key := range entry {
			if !allowed[key] {
				t.Errorf("the log entry has the field %q; only method, path, status and timing may be logged", key)
			}
		}
	}
	first, second, failed := entries[0], entries[1], entries[2]
	if first["method"] != "POST" || first["path"] != "/api/2.0/mlflow/users/create" ||
		first["status"] != float64(429) || first["attempt"] != float64(1) {
		t.Errorf("first entry = %v", first)
	}
	if second["status"] != float64(200) || second["attempt"] != float64(2) {
		t.Errorf("second entry = %v", second)
	}
	if _, timed := second["duration_ms"].(float64); !timed {
		t.Errorf("second entry has no duration: %v", second)
	}
	if _, answered := failed["status"]; answered || failed["path"] != "/gone" {
		t.Errorf("entry of the failed request = %v", failed)
	}
}
