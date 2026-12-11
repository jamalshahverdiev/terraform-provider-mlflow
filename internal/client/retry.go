package client

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"
)

const (
	backoffBase = 500 * time.Millisecond
	backoffCap  = 10 * time.Second
	// retryAfterCap bounds what the server may ask for. Honouring an hour
	// would look like a hung Terraform run.
	retryAfterCap = 60 * time.Second
)

// retryPolicy decides how often a request is sent again and how long to
// wait. The two functions and the first pause are fields so that tests can
// count the waits, or shorten them, instead of sitting through them.
type retryPolicy struct {
	max int
	// base is the pause before the first retry; it doubles from there.
	base   time.Duration
	sleep  func(ctx context.Context, wait time.Duration) error
	jitter func(wait time.Duration) time.Duration
}

func newRetryPolicy(maxRetries int) retryPolicy {
	return retryPolicy{max: maxRetries, base: backoffBase, sleep: sleep, jitter: jitter}
}

// retryable reports whether sending the request again is safe and may help.
//
// A GET changes nothing, and neither does a search that is sent as a POST,
// so both are repeated whenever the failure may pass: no answer, or a
// status that a busy server or its proxy returns.
//
// A write is repeated after a 429, whatever it does: what limits the rate
// refused the request before acting on it.
//
// No other answer proves that a write was not applied. A 502 or 504 comes
// from a proxy that lost the answer to a write MLflow may have completed.
// MLflow's own 503 with TEMPORARILY_UNAVAILABLE proves nothing either:
// under the basic-auth app a create stores the object first and writes the
// creator's permission to the auth database afterwards, and when that
// second step fails on a busy database the answer is this 503 for an object
// that exists. A second POST would be told RESOURCE_ALREADY_EXISTS about
// the object the first one made. So after that 503 only a write marked
// idempotent is sent again; for any other the caller gets the error, which
// IsAmbiguousWrite recognises. 500 is never repeated: INVALID_STATE is a
// 500 and final.
func retryable(r request, err error) bool {
	if requestErr, ok := errors.AsType[*RequestError](err); ok {
		return r.changesNothing() && !requestErr.final
	}
	apiErr, ok := errors.AsType[*APIError](err)
	if !ok {
		return false
	}
	if apiErr.Status == http.StatusTooManyRequests {
		return true
	}
	if apiErr.workspacesOff() {
		// A 503 like the ones below, but the server will say the same
		// until it is restarted with workspaces.
		return false
	}
	if !r.changesNothing() {
		return r.idempotent && apiErr.Status == http.StatusServiceUnavailable &&
			apiErr.Code == codeTemporarilyUnavailable
	}
	switch apiErr.Status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// wait returns how long to pause before the retry with this number,
// counted from zero: the backoff doubles up to its cap and is spread by
// jitter, and a Retry-After of the server extends it.
func (p retryPolicy) wait(retry int, answer *response) time.Duration {
	return max(p.jitter(p.backoff(retry)), min(retryAfter(answer), retryAfterCap))
}

// backoff doubles step by step instead of shifting by the retry number,
// which would overflow for a large one.
func (p retryPolicy) backoff(retry int) time.Duration {
	wait := p.base
	for range retry {
		if wait >= backoffCap {
			break
		}
		wait *= 2
	}
	return min(wait, backoffCap)
}

// retryAfter reads the header in both of its forms, seconds and a date.
func retryAfter(answer *response) time.Duration {
	if answer == nil {
		return 0
	}
	value := answer.header.Get("Retry-After")
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		return max(time.Until(date), 0)
	}
	return 0
}

// jitter picks a wait between half and all of the backoff, so that the
// parallel operations of one Terraform run do not return in step.
func jitter(wait time.Duration) time.Duration {
	half := wait / 2
	return half + rand.N(half+1)
}

func sleep(ctx context.Context, wait time.Duration) error {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
