package acctest

import (
	"testing"
)

// TestAccLaneServersAreWhatTheyClaim holds every other acceptance test up:
// they trust the declaration of the lane, and this test checks the
// declaration against the servers. Each declared server has to be there, be
// what its name promises, and be recognised by the client as exactly what
// was declared, the release included.
func TestAccLaneServersAreWhatTheyClaim(t *testing.T) {
	if !Enabled() {
		t.Skip("acceptance tests run with TF_ACC=1 against the test servers; use make testacc")
	}
	lane := DeclaredLane(t)
	for _, server := range lane.Servers {
		t.Run(string(server), func(t *testing.T) {
			target := Use(t, server)
			detected, err := target.Client(t).Server(t.Context())
			if err != nil {
				t.Fatalf("the client cannot identify the server: %v", err)
			}
			if detected.Version != lane.Version {
				t.Errorf("the lane declares MLflow %s and the server runs %s", lane.Version, detected.Version)
			}
			if detected != target.Declared {
				t.Errorf("the client sees\n  %+v\nand the lane declares\n  %+v", detected, target.Declared)
			}
		})
	}
}
