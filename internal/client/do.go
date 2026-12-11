package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// maxResponseBytes caps what is read of an answer. Nothing the provider
// asks for comes near it; a larger body is a mistake or an attack.
const maxResponseBytes = 8 << 20

// Roots of the two API versions MLflow serves under the tracking URI.
const (
	api2 = "/api/2.0/mlflow"
	api3 = "/api/3.0/mlflow"
)

// request is one call to the server.
type request struct {
	method string
	// path is relative to the tracking URI.
	path  string
	query url.Values
	// body is sent as JSON when it is not nil.
	body any
	// bare leaves the workspace header away: the questions asked to find
	// out what the server is belong to no workspace, and a server without
	// workspaces fails any request that carries the header.
	bare bool
	// idempotent marks a write that leaves the server the same whether it
	// arrives once or twice: setting a value, deleting an object. Only such
	// a write is sent again after MLflow's "temporarily unavailable". A
	// create is not: see retryable.
	idempotent bool
	// reads marks a request that changes nothing although it is no GET:
	// MLflow's searches take what they look for in a body. It is treated
	// as a GET is: repeated whenever the failure may pass, and never
	// reported as a write that may have been applied.
	reads bool
}

// changesNothing reports whether the request only reads.
func (r request) changesNothing() bool {
	return r.method == http.MethodGet || r.reads
}

// response is a complete answer; the body has been read and closed.
type response struct {
	status int
	header http.Header
	body   []byte
}

// decode reads the body as JSON into out.
func (r *response) decode(out any) error {
	if err := json.Unmarshal(r.body, out); err != nil {
		return fmt.Errorf("the answer is not the JSON MLflow sends: %w", err)
	}
	return nil
}

// call is what every API method uses: it makes sure the server is one the
// provider accepts, refuses a workspace the server cannot have, sends the
// request and decodes the answer into out when out is not nil.
func (c *Client) call(ctx context.Context, r request, out any) error {
	info, err := c.Server(ctx)
	if err != nil {
		return err
	}
	if c.workspace != "" && !info.WorkspacesEnabled {
		// The server would fail the request with FEATURE_DISABLED as an
		// HTTP 500; this says the same before anything is sent.
		return fmt.Errorf("the workspace %q is set, but the MLflow server at %s runs without workspaces",
			c.workspace, c.base)
	}
	answer, err := c.do(ctx, r)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := answer.decode(out); err != nil {
		return fmt.Errorf("%s %s: %w", r.method, r.path, err)
	}
	return nil
}

// do sends one request, again and again while the retry policy allows it,
// and returns the first success or the last failure. Every request of the
// client goes through here.
func (c *Client) do(ctx context.Context, r request) (*response, error) {
	var payload []byte
	if r.body != nil {
		encoded, err := json.Marshal(r.body)
		if err != nil {
			return nil, fmt.Errorf("%s %s: encode the request: %w", r.method, r.path, err)
		}
		payload = encoded
	}
	for retry := 0; ; retry++ {
		answer, err := c.attempt(ctx, r, payload, retry+1)
		if err == nil {
			return answer, nil
		}
		if ctx.Err() != nil || !retryable(r, err) {
			return nil, err
		}
		if retry >= c.retry.max {
			if retry == 0 {
				// Retries are switched off; there is nothing to count.
				return nil, err
			}
			return nil, fmt.Errorf("%w (after %d attempts)", err, retry+1)
		}
		if sleepErr := c.retry.sleep(ctx, c.retry.wait(retry, answer)); sleepErr != nil {
			return nil, fmt.Errorf("%w (gave up waiting for a retry: %w)", err, sleepErr)
		}
	}
}

// attempt is one exchange. It returns the answer together with an APIError
// when the status is not a success, so that do can read Retry-After.
func (c *Client) attempt(ctx context.Context, r request, payload []byte, number int) (*response, error) {
	httpRequest, err := c.newRequest(ctx, r, payload)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	answer, err := c.exchange(httpRequest)

	// Method, path, status and timing only: headers carry the credentials,
	// and bodies carry passwords and secret values.
	fields := map[string]any{
		"method":      r.method,
		"path":        r.path,
		"attempt":     number,
		"duration_ms": time.Since(start).Milliseconds(),
	}
	if err != nil {
		tflog.Debug(ctx, "MLflow request got no answer", fields)
		return nil, &RequestError{
			Method: r.method, Path: r.path, Err: err, final: errors.Is(err, errTooLarge), reads: r.reads,
		}
	}
	fields["status"] = answer.status
	tflog.Debug(ctx, "MLflow request", fields)

	if answer.status < 200 || answer.status > 299 {
		apiErr := newAPIError(r.method, r.path, answer)
		apiErr.reads = r.reads
		if c.sendsWorkspace(r) && apiErr.namesMissingWorkspace(c.workspace) {
			apiErr.MissingWorkspace = c.workspace
		}
		return answer, apiErr
	}
	return answer, nil
}

// sendsWorkspace reports whether the request carries the workspace header.
func (c *Client) sendsWorkspace(r request) bool {
	return c.workspace != "" && !r.bare
}

func (c *Client) newRequest(ctx context.Context, r request, payload []byte) (*http.Request, error) {
	target := c.base.JoinPath(r.path)
	target.RawQuery = r.query.Encode()

	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, r.method, target.String(), body)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", r.method, r.path, err)
	}
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("User-Agent", c.userAgent)
	// After the provider's own, so that a User-Agent among the extra headers
	// wins: a proxy may let only the agents through that it knows. The other
	// headers set here cannot be extra headers at all.
	for name, value := range c.headers {
		httpRequest.Header.Set(name, value)
	}
	if payload != nil {
		httpRequest.Header.Set("Content-Type", "application/json")
	}
	switch {
	case c.username != "":
		httpRequest.SetBasicAuth(c.username, c.password)
	case c.token != "":
		httpRequest.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.sendsWorkspace(r) {
		httpRequest.Header.Set(workspaceHeader, c.workspace)
	}
	return httpRequest, nil
}

var errTooLarge = fmt.Errorf("the answer is larger than %d MiB", maxResponseBytes>>20)

// exchange sends the request and reads the whole answer. The error is the
// cause alone: net/http wraps it with the method and the full URL, which
// the caller names itself, without the query.
func (c *Client) exchange(httpRequest *http.Request) (*response, error) {
	httpResponse, err := c.http.Do(httpRequest)
	if err != nil {
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			return nil, urlErr.Err
		}
		return nil, err
	}
	defer func() { _ = httpResponse.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(httpResponse.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read the answer: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, errTooLarge
	}
	return &response{status: httpResponse.StatusCode, header: httpResponse.Header, body: body}, nil
}
