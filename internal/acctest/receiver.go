package acctest

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// envReceiver is the address at which the tests read what the receiver of
// test/server/compose.yaml got. hack/testacc.sh sets it.
const envReceiver = "MLFLOW_ACC_RECEIVER_URL"

// receiverInside is the address of the same receiver for the test servers:
// its name on their network, and its port there.
const receiverInside = "http://receiver:8080"

// Inbox is a path of the receiver that belongs to one test. The test
// servers deliver webhooks to it, and the test reads what arrived.
type Inbox struct {
	// URL is the address a webhook has to call.
	URL string
	// outside is the address of the same path for the test.
	outside string
}

// NewInbox returns an inbox that nothing was delivered to.
func NewInbox(t *testing.T) Inbox {
	t.Helper()
	address := strings.TrimRight(os.Getenv(envReceiver), "/")
	if address == "" {
		t.Fatalf("%s is not set; hack/testacc.sh sets it", envReceiver)
	}
	path := "/" + url.PathEscape(RandomName("inbox"))
	return Inbox{URL: receiverInside + path, outside: address + path}
}

// Delivery is one call of a webhook, as it arrived.
type Delivery struct {
	Method string
	// Headers are the headers by their names in lower case.
	Headers map[string]string
	// Body holds the exact bytes, which are what the signature is over.
	Body []byte
}

// Deliveries returns what was delivered so far, the oldest first.
func (in Inbox) Deliveries(ctx context.Context) ([]Delivery, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	status, body, err := get(ctx, in.outside, false)
	if err != nil {
		return nil, fmt.Errorf("ask the receiver: %w; is it running? (make server-up)", err)
	}
	var recorded []struct {
		Method  string            `json:"method"`
		Headers map[string]string `json:"headers"`
		// Go reads base64 into bytes.
		Body []byte `json:"body"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &recorded) != nil {
		return nil, fmt.Errorf("the receiver answers with %d %.200q, want a list of deliveries", status, body)
	}
	deliveries := make([]Delivery, len(recorded))
	for i, one := range recorded {
		deliveries[i] = Delivery(one)
	}
	return deliveries, nil
}

// The headers of a delivery. The signature is there only when the webhook
// has a secret.
const (
	headerDeliveryID = "x-mlflow-delivery-id"
	headerTimestamp  = "x-mlflow-timestamp"
	headerSignature  = "x-mlflow-signature"
)

// Signed reports whether the delivery carries a signature at all.
func (d Delivery) Signed() bool {
	return d.Headers[headerSignature] != ""
}

// SignedWith reports whether the delivery is signed with a secret. It is
// what a receiver does that trusts nobody else: the signature is "v1," and
// the HMAC-SHA256, in base64, of the id of the delivery, its timestamp and
// the raw body, joined by periods.
func (d Delivery) SignedWith(secret string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(d.Headers[headerDeliveryID] + "." + d.Headers[headerTimestamp] + "."))
	mac.Write(d.Body)
	want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(d.Headers[headerSignature]))
}

// At returns the inbox for a path under this one. A server that is given
// the address of an inbox as the base of an API calls paths under it: the
// AI Gateway sends a chat to <base>/chat/completions.
func (in Inbox) At(path string) Inbox {
	return Inbox{URL: in.URL + path, outside: in.outside + path}
}

// headerAuthorization is where a call to a provider of models in the manner
// of OpenAI carries its key.
const headerAuthorization = "authorization"

// CalledWithKey reports whether the call carried a key as its credentials,
// as the AI Gateway sends the value of a gateway secret to the model. It
// compares and returns nothing of what the call carried, so that no key
// gets into the output of a test.
func (d Delivery) CalledWithKey(key string) bool {
	return hmac.Equal([]byte("Bearer "+key), []byte(d.Headers[headerAuthorization]))
}
