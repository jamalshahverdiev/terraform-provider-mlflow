package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

// detection holds what the server said about itself. It is shared by a
// client and its InWorkspace copies, so one provider asks once.
type detection struct {
	mu sync.Mutex
	// kept is the answer every later call gets; nil until there is one.
	kept *identity
	// asking is the question in flight; nil when nobody asks.
	asking *identity
}

// identity is one round of asking the server what it is.
type identity struct {
	// done is closed when the round is over and the other fields are set.
	done chan struct{}
	info capability.ServerInfo
	err  error
	// abandoned says that the round ended because its caller's context
	// did, which tells the callers that waited for it nothing.
	abandoned bool
}

// Server returns what the server is: its version, its stores and switches,
// and who the provider is to it. The server is asked on the first call, and
// calls that arrive meanwhile wait for that answer instead of asking too.
//
// What the server said is kept for the life of the client, also when it is
// a refusal: a release that is too old, credentials that are rejected, an
// address that is not MLflow's. A failure that says nothing about the
// server is not kept: no answer, a status of a busy server or proxy, a
// cancelled call. The callers that waited share it, and the next call asks
// again, so that one bad moment does not fail the rest of a run.
func (c *Client) Server(ctx context.Context) (capability.ServerInfo, error) {
	found := c.detection
	for {
		found.mu.Lock()
		if found.kept != nil {
			kept := found.kept
			found.mu.Unlock()
			return kept.info, kept.err
		}
		round := found.asking
		if round == nil {
			round = &identity{done: make(chan struct{})}
			found.asking = round
			found.mu.Unlock()
			return c.ask(ctx, round)
		}
		found.mu.Unlock()

		// Not under the lock: a caller whose own context ends leaves, while
		// the one that asks may still be waiting for the network.
		select {
		case <-round.done:
			if !round.abandoned {
				return round.info, round.err
			}
		case <-ctx.Done():
			return capability.ServerInfo{}, fmt.Errorf("waiting to hear what the MLflow server at %s is: %w",
				c.base, context.Cause(ctx))
		}
	}
}

// ask runs one round and files its result.
func (c *Client) ask(ctx context.Context, round *identity) (capability.ServerInfo, error) {
	round.info, round.err = c.detect(ctx)
	round.abandoned = round.err != nil && ctx.Err() != nil

	found := c.detection
	found.mu.Lock()
	found.asking = nil
	if !round.abandoned && !IsPassing(round.err) {
		found.kept = round
	}
	found.mu.Unlock()
	close(round.done)
	return round.info, round.err
}

// IsPassing reports a failure that may be gone the next time and says
// nothing about what the server is: it did not answer, or the answer was
// that of a busy server or of a proxy that could not reach it. These are
// the failures a GET is retried on. A plan that only needs to know what the
// server is may leave the question open after one; an apply may not.
func IsPassing(err error) bool {
	if _, ok := errors.AsType[*RequestError](err); ok {
		return true
	}
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && (apiErr.Status == http.StatusTooManyRequests || apiErr.Status >= http.StatusInternalServerError)
}

func (c *Client) detect(ctx context.Context) (capability.ServerInfo, error) {
	var info capability.ServerInfo
	version, err := c.serverVersion(ctx)
	if err != nil {
		return info, err
	}
	info.Version = version
	if err := c.serverInfo(ctx, &info); err != nil {
		return info, err
	}
	if err := c.currentUser(ctx, &info); err != nil {
		return info, err
	}
	return info, nil
}

// serverVersion asks GET /version, which answers with the bare release
// number. It is the first request the provider sends, so it is also where
// wrong credentials and a proxy in the way are told apart from everything
// else, and where a release that is too old is refused. A server that will
// not say its version is not an error: the auth app of some releases denies
// this route to users who are not administrators, and the provider works
// for them all the same.
func (c *Client) serverVersion(ctx context.Context) (capability.Version, error) {
	r := request{method: http.MethodGet, path: "/version", bare: true}
	answer, err := c.do(ctx, r)
	if err != nil {
		apiErr, ok := errors.AsType[*APIError](err)
		switch {
		case IsUnauthenticated(err), IsRedirect(err):
			return capability.Version{}, c.explain(err)
		case ok && apiErr.Status < http.StatusInternalServerError && apiErr.Status != http.StatusTooManyRequests:
			return capability.Version{}, nil
		default:
			return capability.Version{}, err
		}
	}
	reported := strings.TrimSpace(string(answer.body))
	version, err := capability.ParseVersion(reported)
	if err != nil {
		if isHTML(answer.body) {
			return capability.Version{}, c.proxyAnswered(r, answer)
		}
		return capability.Version{}, nil
	}
	// Compared here, where the answer is at hand, and not by the caller: a
	// server that says 0.0.0 parses to the zero Version, which to everyone
	// else means "not known" and would pass.
	if oldest := capability.Oldest(); version.Less(oldest) {
		return capability.Version{}, fmt.Errorf("the server at %s runs MLflow %s, which is older than %s, "+
			"the oldest release this provider is tested against", c.base, reported, oldest)
	}
	return version, nil
}

// serverInfo asks GET server-info for the store type and the switches.
func (c *Client) serverInfo(ctx context.Context, info *capability.ServerInfo) error {
	r := request{method: http.MethodGet, path: api3 + "/server-info", bare: true}
	answer, err := c.do(ctx, r)
	if err != nil {
		// Every release the provider accepts lets every user it knows read
		// server-info. A refusal here comes from the auth app guarding a
		// path it does not know, which is what the newest release answers
		// to a user who is not an administrator, so it is the same mistake
		// as a missing route: the address is not where MLflow's API is.
		if IsHostRefused(err) {
			return c.explain(err)
		}
		if IsRouteMissing(err) || IsPermissionDenied(err) {
			return fmt.Errorf("%s does not answer like an MLflow server of release %s or newer; check that "+
				"the tracking URI is the address of the server, with its static prefix if it has one: %w",
				c.base, capability.Oldest(), err)
		}
		return c.explain(err)
	}
	var body struct {
		StoreType         string `json:"store_type"`
		WorkspacesEnabled bool   `json:"workspaces_enabled"`
		FeaturesEnabled   struct {
			Gateway *bool `json:"gateway"`
		} `json:"features_enabled"`
	}
	if err := answer.decode(&body); err != nil {
		return c.unreadable(r, answer, err)
	}
	info.StoreType = body.StoreType
	info.WorkspacesEnabled = body.WorkspacesEnabled
	// Releases without the gateway switch always serve the gateway, which
	// only works on a database.
	info.GatewayEnabled = body.StoreType == capability.SQLStore
	if body.FeaturesEnabled.Gateway != nil {
		info.GatewayEnabled = *body.FeaturesEnabled.Gateway
	}
	return nil
}

// currentUser asks GET users/current, a route only the basic-auth app has.
// Without the app the web framework answers with its own 404 page.
func (c *Client) currentUser(ctx context.Context, info *capability.ServerInfo) error {
	r := request{method: http.MethodGet, path: api2 + "/users/current", bare: true}
	answer, err := c.do(ctx, r)
	switch {
	case IsRouteMissing(err):
		return nil
	case IsPermissionDenied(err):
		// Something checks permissions, so there is an auth app; it will
		// not say who the user is.
		info.AuthEnabled = true
		return nil
	case err != nil:
		return c.explain(err)
	}
	var body struct {
		User *User `json:"user"`
	}
	if err := answer.decode(&body); err != nil {
		return c.unreadable(r, answer, err)
	}
	if body.User == nil {
		return c.unreadable(r, answer, errors.New(`the answer has no "user"`))
	}
	info.AuthEnabled = true
	info.CurrentUser = body.User.Username
	info.IsAdmin = body.User.IsAdmin
	return nil
}

// explain adds what the user can do about an error of one of the first
// requests. Other errors pass unchanged.
func (c *Client) explain(err error) error {
	switch {
	case IsUnauthenticated(err):
		return fmt.Errorf("authentication failed: the MLflow server at %s %s: %w", c.base, c.credentialsHint(), err)
	case IsHostRefused(err):
		// The version route is exempt from the check, so this is the first
		// request that meets it. The server compares the Host header as it
		// was sent, with the port when the address has one.
		return fmt.Errorf("the MLflow server at %s refuses requests addressed to the host %q: unless it is "+
			"told otherwise, it accepts only localhost and private network addresses. Start the server with "+
			"--allowed-hosts or the MLFLOW_SERVER_ALLOWED_HOSTS environment variable, naming %q exactly as "+
			"written here (a list set there replaces the defaults): %w", c.base, c.base.Host, c.base.Host, err)
	case IsRedirect(err):
		return fmt.Errorf("the MLflow server at %s redirects to another address, as an authenticating proxy "+
			"in front of it does to ask for a login; give the provider what the proxy accepts "+
			"(token or headers), or the address behind it: %w", c.base, err)
	default:
		return err
	}
}

func (c *Client) credentialsHint() string {
	switch {
	case c.username != "":
		return fmt.Sprintf("rejected the password of user %q", c.username)
	case c.token != "":
		return "rejected the token"
	default:
		return "asks for credentials and the provider has none; set username and password, or token"
	}
}

// proxyAnswered is the error for an HTML page where MLflow sends text or
// JSON: the login page of a proxy, served with status 200.
func (c *Client) proxyAnswered(r request, answer *response) error {
	return fmt.Errorf("%s %s at %s was answered with %s instead of MLflow's answer, as an authenticating "+
		"proxy in front of the server does to ask for a login; give the provider what the proxy accepts "+
		"(token or headers), or the address behind it", r.method, r.path, c.base, readable(answer.body))
}

func (c *Client) unreadable(r request, answer *response, err error) error {
	if isHTML(answer.body) {
		return c.proxyAnswered(r, answer)
	}
	return fmt.Errorf("%s %s at %s: %w", r.method, r.path, c.base, err)
}
