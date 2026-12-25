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

// Member creates an account that is not an administrator and gives it the
// role of a member in a workspace of the server, for the life of the test.
// On a server with workspaces a user without a role can do nothing; a
// member creates experiments and registered models in the workspace and
// manages the ones it created. The workspace has to be one the server
// created, as Workspace does: the default workspace comes without the role.
func (target Target) Member(t *testing.T, workspace string) (username, password string) {
	t.Helper()
	return target.holder(t, workspace, client.MemberRole)
}

// Manager is Member for the other role the server makes with a workspace:
// its holder may manage the workspace, which is what the basic-auth app
// asks of a user who is not an administrator and manages the roles of a
// workspace and their permissions.
func (target Target) Manager(t *testing.T, workspace string) (username, password string) {
	t.Helper()
	return target.holder(t, workspace, client.ManagerRole)
}

// holder creates an account that is not an administrator and gives it a
// role that the server made with a workspace.
func (target Target) holder(t *testing.T, workspace, roleName string) (username, password string) {
	t.Helper()
	admin := target.Client(t)
	roles, err := admin.ListRoles(t.Context(), workspace)
	if err != nil {
		t.Fatalf("list the roles of the workspace %q on %q: %v", workspace, target.Server, err)
	}
	username, password = target.User(t)
	for _, role := range roles {
		if role.Name != roleName {
			continue
		}
		// Gone with the user, or with the workspace, whichever the test
		// removes first.
		if _, err := admin.AssignRole(t.Context(), username, role.ID); err != nil {
			t.Fatalf("give the user %q the role %q of the workspace %q: %v", username, role.Name, workspace, err)
		}
		return username, password
	}
	t.Fatalf("the workspace %q on %q has no role %q; its roles are %+v", workspace, target.Server, roleName, roles)
	return "", ""
}

// Workspace creates a workspace for the life of the test and returns its
// name. Everything the test left in it is removed with it, for good: an
// experiment that the provider destroyed is only marked as deleted, and
// would keep the workspace from being deleted in any other way.
func (target Target) Workspace(t *testing.T) string {
	t.Helper()
	admin := target.Client(t)
	name := WorkspaceName()
	if _, err := admin.CreateWorkspace(t.Context(), client.WorkspaceSettings{Name: name}); err != nil {
		t.Fatalf("create the workspace %q on %q: %v", name, target.Server, err)
	}
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := RemoveWorkspace(cleanup, admin, name); err != nil {
			t.Errorf("delete the workspace %q on %q: %v", name, target.Server, err)
		}
	})
	return name
}

// RemoveWorkspace deletes a workspace of a test with all it holds, for
// good, and is content with one that is gone already. The client sends the
// delete of a workspace once. So after an answer that leaves open whether
// it was applied, the workspace is read, and one that is still there is
// deleted once more: a test must not fail because the server was busy when
// the test was over.
func RemoveWorkspace(ctx context.Context, admin *client.Client, name string) error {
	err := admin.DeleteWorkspace(ctx, name, client.WorkspaceCascade)
	if !client.IsAmbiguousWrite(err) {
		return ignoreNotFound(err)
	}
	if _, readErr := admin.GetWorkspace(ctx, name); client.IsNotFound(readErr) {
		return nil
	}
	return ignoreNotFound(admin.DeleteWorkspace(ctx, name, client.WorkspaceCascade))
}

func ignoreNotFound(err error) error {
	if client.IsNotFound(err) {
		return nil
	}
	return err
}

// WorkspaceName returns a name for a workspace of a test, which no other
// test has: lower case, and at most 63 characters, as the server wants it.
func WorkspaceName() string {
	return "tfacc-" + strings.ToLower(testingacctest.RandStringFromCharSet(10, testingacctest.CharSetAlphaNum))
}

// RemoveForGood removes a deleted experiment of the server's default
// workspace permanently, the way an administrator of a real server does
// with `mlflow gc`. No API does that, so the command runs inside the
// server's container, through hack/server.sh. Several experiments are
// their ids with commas between, which is how the command takes them.
//
// It also removes every deleted run of every other experiment of that
// server. A test that relies on deleted runs must not run in parallel with
// a test that calls this.
func (target Target) RemoveForGood(t *testing.T, experimentID string) {
	t.Helper()
	command := exec.CommandContext(t.Context(), filepath.Join(repositoryRoot(t), "hack", "server.sh"),
		"gc", string(target.Server), experimentID)
	command.Env = os.Environ()
	output, err := command.CombinedOutput()
	if err == nil {
		return
	}
	hint := ""
	if strings.Contains(string(output), movedArtifacts) {
		// What no later run of the command gets past: see the rule about
		// experiments that are moved in AGENTS.md.
		hint = "\n\nThe default workspace of this server has a deleted run whose artifacts are under the path of a " +
			"workspace that is gone: a delete of that workspace with SET_DEFAULT moved its experiment there. `mlflow gc` " +
			"fails on it from then on, for every experiment. Start the servers anew (make server-down server-up), and " +
			"look for the test that had an experiment with a run moved."
	}
	t.Fatalf("remove the experiment %s of %q for good: %v\n%s%s", experimentID, target.Server, err, output, hint)
}

// movedArtifacts is how the server refuses the artifacts of a run to the
// default workspace when their path names another one.
const movedArtifacts = "Artifact path targets workspace"

// The environment of the test framework that StateRm reads: the CLI the
// run drives, and where the framework keeps its working directories.
const (
	envCLIPath = "TF_ACC_TERRAFORM_PATH"
	envTempDir = "TF_ACC_TEMP_DIR"
)

// StateRm takes a resource out of the Terraform state of the running test
// with the `state rm` command of the CLI under test, as a user does whose
// resource can no longer be read. The command asks the provider nothing.
//
// The test framework has no step for it: each of its steps plans, and a
// plan reads the resource first; OpenTofu reads it even before it forgets
// it for a `removed` block. So the command runs in the working directory
// the framework made for this test, which is found by a text that only the
// configuration of this test holds, such as a random name. The
// configuration is the one of the last step that had one.
func StateRm(t *testing.T, marker, address string) {
	t.Helper()
	command := exec.CommandContext(t.Context(), os.Getenv(envCLIPath), "state", "rm", address)
	command.Dir = workingDirectory(t, marker)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("state rm %s: %v\n%s", address, err, output)
	}
}

// workingDirectory finds the directory in which the framework runs the CLI
// for the test whose configuration holds a text that no other one does.
func workingDirectory(t *testing.T, marker string) string {
	t.Helper()
	base := os.Getenv(envTempDir)
	if base == "" {
		base = os.TempDir()
	}
	// The framework writes the configuration of a step into a directory
	// of its own below one it makes for the process.
	written, err := filepath.Glob(filepath.Join(base, "plugintest*", "work*", "*.tf"))
	if err != nil {
		t.Fatalf("look for the working directory of the test: %v", err)
	}
	var found []string
	for _, file := range written {
		content, err := os.ReadFile(file)
		if err == nil && strings.Contains(string(content), marker) {
			found = append(found, filepath.Dir(file))
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d working directories below %s hold a configuration with %q, want one: %v",
			len(found), base, marker, found)
	}
	return found[0]
}

// FilesOfTestWith returns the files of the running test that hold a text:
// the state, its backup, the plan, whatever Terraform wrote into the
// working directory the framework made. The configuration is left out, the
// copy in the plan included. The directory is found as in StateRm.
func FilesOfTestWith(t *testing.T, marker, text string) []string {
	t.Helper()
	return filesWith(t, workingDirectory(t, marker), text)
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
