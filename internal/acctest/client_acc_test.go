package acctest

import (
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// TestAccClientTellsAMissingWorkspaceFromAMissingObject asks a real server
// for an object that does not exist, once in a workspace that exists and
// once in one that does not. MLflow answers both with the same error code.
// The client tells them apart by the server's wording, which only a real
// server of each release can confirm: read as one, a misspelt workspace
// would make every object of a state look deleted.
func TestAccClientTellsAMissingWorkspaceFromAMissingObject(t *testing.T) {
	target := Use(t, AuthWS)
	admin := target.Client(t)
	nobody := RandomName("user")

	for _, workspace := range []string{"", "default"} {
		err := admin.InWorkspace(workspace).DeleteUser(t.Context(), nobody)
		if !client.IsNotFound(err) || client.IsWorkspaceMissing(err) {
			t.Errorf("deleting a user that does not exist, in the workspace %q: %v\n"+
				"want an error that IsNotFound and not IsWorkspaceMissing", workspace, err)
		}
	}

	nowhere := RandomName("workspace")
	err := admin.InWorkspace(nowhere).DeleteUser(t.Context(), nobody)
	if !client.IsWorkspaceMissing(err) || client.IsNotFound(err) {
		t.Errorf("deleting a user in the workspace %q, which does not exist: %v\n"+
			"want an error that IsWorkspaceMissing and not IsNotFound", nowhere, err)
	}
}
