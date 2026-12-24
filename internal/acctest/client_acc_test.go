package acctest

import (
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// TestAccClientTellsAMissingWorkspaceFromAMissingObject asks a real server
// for an object that does not exist, in a workspace that exists and in one
// that does not. MLflow answers both with the same error code.
// The client tells them apart by the server's wording, which only a real
// server of each release can confirm: read as one, a misspelt workspace
// would make every object of a state look deleted.
func TestAccClientTellsAMissingWorkspaceFromAMissingObject(t *testing.T) {
	target := Use(t, AuthWS)
	admin := target.Client(t)
	// An id that no test server gives an experiment.
	const nothing = "987654321"

	for _, workspace := range []string{"", "default"} {
		_, err := admin.InWorkspace(workspace).GetExperiment(t.Context(), nothing)
		if !client.IsNotFound(err) || client.IsWorkspaceMissing(err) {
			t.Errorf("reading an experiment that does not exist, in the workspace %q: %v\n"+
				"want an error that IsNotFound and not IsWorkspaceMissing", workspace, err)
		}
	}

	nowhere := RandomName("workspace")
	_, err := admin.InWorkspace(nowhere).GetExperiment(t.Context(), nothing)
	if !client.IsWorkspaceMissing(err) || client.IsNotFound(err) {
		t.Errorf("reading an experiment in the workspace %q, which does not exist: %v\n"+
			"want an error that IsWorkspaceMissing and not IsNotFound", nowhere, err)
	}

	// A user is in no workspace, and a call about one goes to none: the
	// same client is answered about the user. With the header of that
	// workspace the server would answer about the workspace here too.
	nobody := RandomName("user")
	if _, err := admin.InWorkspace(nowhere).GetUser(t.Context(), nobody); !client.IsNotFound(err) || client.IsWorkspaceMissing(err) {
		t.Errorf("reading a user that does not exist, with a client for the workspace %q, which does not exist: %v\n"+
			"want an error that IsNotFound and not IsWorkspaceMissing", nowhere, err)
	}
}
