package acctest

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// realDelivery is a test delivery of MLflow 3.18.1 for a webhook with the
// secret "probe-secret", as the receiver of the test servers recorded it.
// Without a signature made by MLflow itself the check of signatures would
// only be held to its own reading of the rule.
func realDelivery() Delivery {
	return Delivery{
		Method: "POST",
		Headers: map[string]string{
			"x-mlflow-delivery-id": "a46990eb-5a7c-415e-94d1-d7979bbaa3ee",
			"x-mlflow-timestamp":   "1797528336",
			"x-mlflow-signature":   "v1,+dCRXgXWFk7vP19M8bz0WvsLd0vptPOXbpAJpKo5Xcc=",
		},
		Body: []byte(`{"entity": "model_version_tag", "action": "set", "timestamp": "2026-12-17T17:25:36.415328+00:00", ` +
			`"data": {"name": "example_model", "version": "1", "key": "example_key", "value": "example_value"}}`),
	}
}

func TestSignedWith(t *testing.T) {
	t.Parallel()
	const secret = "probe-secret"
	tests := []struct {
		name   string
		secret string
		header map[string]string
		body   string
		want   bool
	}{
		{name: "as MLflow signed it", secret: secret, want: true},
		{name: "another secret", secret: "another"},
		{name: "no secret", secret: ""},
		{name: "another body", secret: secret, body: "{}"},
		{name: "another timestamp", secret: secret, header: map[string]string{"x-mlflow-timestamp": "1797528337"}},
		{name: "another delivery", secret: secret, header: map[string]string{"x-mlflow-delivery-id": "a"}},
		{name: "no signature", secret: secret, header: map[string]string{"x-mlflow-signature": ""}},
	}
	for _, tc := range tests {
		delivery := realDelivery()
		maps.Copy(delivery.Headers, tc.header)
		if tc.body != "" {
			delivery.Body = []byte(tc.body)
		}
		if got := delivery.SignedWith(tc.secret); got != tc.want {
			t.Errorf("%s: SignedWith = %t, want %t", tc.name, got, tc.want)
		}
		if got, want := delivery.Signed(), delivery.Headers["x-mlflow-signature"] != ""; got != want {
			t.Errorf("%s: Signed = %t, want %t", tc.name, got, want)
		}
	}
}

func TestDeliveries(t *testing.T) {
	// An address that is closed, for the last case; see the rule about
	// addresses where nothing listens.
	const nobody = "http://127.0.0.1:1"
	answers := map[string]string{
		"/none": "[]",
		// {} in base64 is e30=.
		"/one":  `[{"method": "POST", "headers": {"x-mlflow-delivery-id": "a"}, "body": "e30="}]`,
		"/page": "<html></html>",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(answers[r.URL.Path]))
	}))
	t.Cleanup(server.Close)

	if got, err := (Inbox{outside: server.URL + "/none"}).Deliveries(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("an empty inbox: %v, %v", got, err)
	}
	got, err := (Inbox{outside: server.URL + "/one"}).Deliveries(t.Context())
	if err != nil || len(got) != 1 || got[0].Method != "POST" || string(got[0].Body) != "{}" || got[0].Headers["x-mlflow-delivery-id"] != "a" {
		t.Errorf("an inbox with one delivery: %+v, %v", got, err)
	}
	if _, err := (Inbox{outside: server.URL + "/page"}).Deliveries(t.Context()); err == nil || !strings.Contains(err.Error(), "want a list of deliveries") {
		t.Errorf("an answer that is no list: %v", err)
	}
	if _, err := (Inbox{outside: nobody}).Deliveries(t.Context()); err == nil || !strings.Contains(err.Error(), "is it running?") {
		t.Errorf("a receiver that is not there: %v", err)
	}

	t.Setenv(envReceiver, "http://127.0.0.1:5005/")
	first, second := NewInbox(t), NewInbox(t)
	if first.URL == second.URL {
		t.Errorf("two inboxes have the same address %s", first.URL)
	}
	path := strings.TrimPrefix(first.URL, receiverInside)
	if path == first.URL || first.outside != "http://127.0.0.1:5005"+path {
		t.Errorf("the servers call %s and the test reads %s; want the same path on both sides", first.URL, first.outside)
	}
}
