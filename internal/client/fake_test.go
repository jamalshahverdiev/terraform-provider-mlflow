package client

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const htmlType = "text/html; charset=utf-8"

// reply is one canned answer of the fake server.
type reply struct {
	status int
	body   string
	header map[string]string
}

// seen is one request as the fake server received it.
type seen struct {
	method string
	path   string
	query  string
	header http.Header
	body   string
}

// fake is an HTTP server that answers from a table and remembers what it
// was asked.
type fake struct {
	*httptest.Server
	mu       sync.Mutex
	requests []seen
}

// newFake starts a server whose answers are looked up by "METHOD /path". A
// request without an entry gets the 404 page of a real MLflow server.
func newFake(t *testing.T, routes map[string]reply) *fake {
	t.Helper()
	return newFakeFunc(t, func(r *http.Request) reply {
		if answer, ok := routes[r.Method+" "+r.URL.Path]; ok {
			return answer
		}
		return reply{status: http.StatusNotFound, body: testdata(t, "missing-route.html")}
	})
}

func newFakeFunc(t *testing.T, answer func(r *http.Request) reply) *fake {
	t.Helper()
	server := &fake{}
	server.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		// Put back, for an answer that depends on what was sent.
		r.Body = io.NopCloser(bytes.NewReader(body))
		server.mu.Lock()
		server.requests = append(server.requests, seen{
			method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, header: r.Header.Clone(), body: string(body),
		})
		server.mu.Unlock()

		chosen := answer(r)
		// MLflow labels its text and HTML answers alike; JSON is JSON.
		contentType := htmlType
		if len(chosen.body) > 0 && chosen.body[0] == '{' {
			contentType = "application/json"
		}
		w.Header().Set("Content-Type", contentType)
		for name, value := range chosen.header {
			w.Header().Set(name, value)
		}
		w.WriteHeader(chosen.status)
		_, _ = io.WriteString(w, chosen.body)
	}))
	t.Cleanup(server.Close)
	return server
}

// seenRequests returns a copy of what the server was asked so far.
func (f *fake) seenRequests() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seen(nil), f.requests...)
}

// count returns how many requests with this method and path arrived.
func (f *fake) count(method, path string) int {
	total := 0
	for _, request := range f.seenRequests() {
		if request.method == method && request.path == path {
			total++
		}
	}
	return total
}

// countQuery returns how many requests with exactly this query arrived.
func (f *fake) countQuery(query string) int {
	total := 0
	for _, request := range f.seenRequests() {
		if request.query == query {
			total++
		}
	}
	return total
}

func testdata(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// waits collects the pauses a client asked for instead of sleeping them.
type waits struct {
	mu   sync.Mutex
	list []time.Duration
}

func (w *waits) sleep(_ context.Context, wait time.Duration) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.list = append(w.list, wait)
	return nil
}

func (w *waits) all() []time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]time.Duration(nil), w.list...)
}

// newTestClient returns a client for the address with four retries that do
// not wait, and the record of the waits it would have made.
func newTestClient(t *testing.T, address string, edit ...func(*Config)) (*Client, *waits) {
	t.Helper()
	cfg := Config{TrackingURI: address, MaxRetries: DefaultMaxRetries, ProviderVersion: "test"}
	for _, change := range edit {
		change(&cfg)
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	recorded := &waits{}
	c.retry.sleep = recorded.sleep
	return c, recorded
}

// A plain server of the newest release: the three answers the provider
// asks for before anything else.
func plainServer(t *testing.T) map[string]reply {
	t.Helper()
	return map[string]reply{
		"GET /version":                    {status: http.StatusOK, body: "3.18.1"},
		"GET /api/3.0/mlflow/server-info": {status: http.StatusOK, body: testdata(t, "server-info-3.18.1.json")},
	}
}

// authServer is plainServer with the basic-auth app answering users/current.
func authServer(t *testing.T) map[string]reply {
	t.Helper()
	routes := plainServer(t)
	routes["GET /api/2.0/mlflow/users/current"] = reply{status: http.StatusOK, body: testdata(t, "users-current.json")}
	return routes
}
