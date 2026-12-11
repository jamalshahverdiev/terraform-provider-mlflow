package acctest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	testingacctest "github.com/hashicorp/terraform-plugin-testing/helper/acctest"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// User creates an account that is not an administrator, for the life of the
// test, and returns its name and its password. A test runs the provider as
// this user to see what MLflow's basic-auth app lets such a user do.
func (target Target) User(t *testing.T) (username, password string) {
	t.Helper()
	admin := target.Client(t)
	username, password = RandomName("user"), RandomName("password")
	created, err := admin.CreateUser(t.Context(), username, password)
	if err != nil {
		t.Fatalf("create the user %q on %q: %v", username, target.Server, err)
	}
	// The context of the test is cancelled before the cleanup runs.
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := admin.DeleteUser(cleanup, username); err != nil {
			t.Errorf("delete the user %q on %q: %v", username, target.Server, err)
		}
	})
	if created.Username != username || created.IsAdmin {
		t.Fatalf("the server created %+v, want the user %q without the admin flag", created, username)
	}
	return username, password
}

// Workspace creates a workspace for the life of the test and returns its
// name. Everything the test left in it is removed with it, for good: an
// experiment that the provider destroyed is only marked as deleted, and
// would keep the workspace from being deleted in any other way.
func (target Target) Workspace(t *testing.T) string {
	t.Helper()
	admin := target.Client(t)
	// A workspace name is lower case, and at most 63 characters.
	name := "tfacc-" + strings.ToLower(testingacctest.RandStringFromCharSet(10, testingacctest.CharSetAlphaNum))
	if err := admin.CreateWorkspace(t.Context(), name); err != nil {
		t.Fatalf("create the workspace %q on %q: %v", name, target.Server, err)
	}
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := admin.DeleteWorkspace(cleanup, name, client.WorkspaceCascade); err != nil {
			t.Errorf("delete the workspace %q on %q: %v", name, target.Server, err)
		}
	})
	return name
}

// RemoveForGood removes a deleted experiment of the server's default
// workspace permanently, the way an administrator of a real server does
// with `mlflow gc`. No API does that, so the command runs inside the
// server's container, through hack/server.sh.
//
// It also removes every deleted run of every other experiment of that
// server. A test that relies on deleted runs must not run in parallel with
// a test that calls this.
func (target Target) RemoveForGood(t *testing.T, experimentID string) {
	t.Helper()
	command := exec.CommandContext(t.Context(), filepath.Join(repositoryRoot(t), "hack", "server.sh"),
		"gc", string(target.Server), experimentID)
	command.Env = os.Environ()
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("remove the experiment %s of %q for good: %v\n%s", experimentID, target.Server, err, output)
	}
}

// repositoryRoot finds the repository from the place of this file, because
// a test runs in the directory of its own package.
func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot tell where the repository is")
	}
	return filepath.Join(filepath.Dir(file), "..", "..")
}
