package provider_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const (
	workspaceType    = "mlflow_workspace"
	workspaceAddress = "mlflow_workspace.this"
)

// withWorkspaces returns the places a workspace can be managed in: the two
// servers that run with workspaces, with the provider as the administrator.
// A workspace is in no workspace, so a place of these names none.
func withWorkspaces() map[acctest.Server][]place {
	return map[acctest.Server][]place{
		acctest.AuthWS:   {{name: "admin", server: acctest.AuthWS}},
		acctest.AuthWSPG: {{name: "admin", server: acctest.AuthWSPG}},
	}
}

// onePlaceWithWorkspaces is the first of withWorkspaces alone, for a test
// of what the provider does and no database decides: the server on
// PostgreSQL checks every password anew, and a step there costs many times
// what it costs elsewhere.
func onePlaceWithWorkspaces() map[acctest.Server][]place {
	return map[acctest.Server][]place{acctest.AuthWS: withWorkspaces()[acctest.AuthWS]}
}

// workspaceName returns a name for a workspace of the test. Whatever the
// test leaves of a workspace of that name is removed when it is over, with
// all the workspace holds: the servers have to serve the next run.
func (s site) workspaceName(t *testing.T) string {
	t.Helper()
	name := acctest.WorkspaceName()
	// The context of the test is cancelled before the cleanup runs.
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := acctest.RemoveWorkspace(cleanup, s.admin, name); err != nil {
			t.Errorf("delete the workspace %q on %q: %v", name, s.target.Server, err)
		}
	})
	return name
}

// workspaceBlock renders one workspace.
func workspaceBlock(label, name string, more ...string) string {
	return block(workspaceType, label, append([]string{fmt.Sprintf("name = %q", name)}, more...)...)
}

// oneWorkspace is a configuration with the provider block and one
// workspace.
func (s site) oneWorkspace(name string, more ...string) string {
	return s.provider + workspaceBlock("this", name, more...)
}

// heldWorkspace is what a test expects the server to hold for a workspace.
type heldWorkspace struct {
	name, description, root string
	// mode is what the state has to say of the delete mode, which the
	// server knows nothing of; RESTRICT when it is empty.
	mode string
}

// workspaceIs is a state check with two halves. The server, asked through
// the second client for the workspace of the state, has to hold what the
// test expects; and the state has to say what the server says.
func (s site) workspaceIs(address string, want heldWorkspace) statecheck.StateCheck {
	return workspaceIs{site: s, address: address, want: want}
}

type workspaceIs struct {
	site    site
	address string
	want    heldWorkspace
}

func (c workspaceIs) CheckState(
	ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse,
) {
	resp.Error = c.check(ctx, req.State)
}

func (c workspaceIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	name := fmt.Sprint(attributes["name"])
	onServer, err := c.site.admin.GetWorkspace(ctx, name)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the workspace %q of the state: %w", c.address, name, err)
	}
	wantMode := c.want.mode
	if wantMode == "" {
		wantMode = string(client.WorkspaceRestrict)
	}
	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	// What is none is null in a state, and an empty text or absent on the
	// server.
	orNil := func(text string) any {
		if text == "" {
			return nil
		}
		return text
	}
	// The server against what the test expects.
	differ("name on the server", onServer.Name, c.want.name)
	differ("description on the server", onServer.Description, c.want.description)
	differ("default_artifact_root on the server", onServer.DefaultArtifactRoot, c.want.root)
	// The state against the server.
	differ("name in the state", attributes["name"], onServer.Name)
	differ("description in the state", attributes["description"], orNil(onServer.Description))
	differ("default_artifact_root in the state", attributes["default_artifact_root"], orNil(onServer.DefaultArtifactRoot))
	differ("delete_mode in the state", attributes["delete_mode"], wantMode)
	if _, has := attributes["id"]; has {
		problems = append(problems, "the state has an id, and a workspace has none")
	}
	if _, has := attributes["workspace"]; has {
		problems = append(problems, "the state has a workspace, and a workspace is in none")
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s:\n  %s", c.address, strings.Join(problems, "\n  "))
	}
	return nil
}

// workspacesGone is the check after a destroy: the server has none of the
// workspaces any more.
func (s site) workspacesGone(names ...*string) func(*terraform.State) error {
	return func(*terraform.State) error {
		for _, name := range names {
			switch _, err := s.admin.GetWorkspace(context.Background(), *name); {
			case err == nil:
				return fmt.Errorf("the workspace %q is still there after the destroy", *name)
			case !client.IsNotFound(err):
				return fmt.Errorf("the workspace %q after the destroy: %w", *name, err)
			}
		}
		return nil
	}
}

// theWorkspace reads a workspace through the second client.
func (s site) theWorkspace(t *testing.T, name string) client.Workspace {
	t.Helper()
	workspace, err := s.admin.GetWorkspace(t.Context(), name)
	if err != nil {
		t.Fatalf("read the workspace %q: %v", name, err)
	}
	return workspace
}

// workspaceWrites returns the requests that changed a workspace: every
// request about workspaces that is no read.
func workspaceWrites(requests []acctest.Request) []string {
	var writes []string
	for _, request := range requests {
		if strings.Contains(request.Path, "/api/3.0/mlflow/workspaces") && request.Method != "GET" {
			writes = append(writes, request.Method+" "+request.Path+" "+request.Body)
		}
	}
	return writes
}

// removeForGood puts experiments that a test moved to the default workspace
// out of the way for good, as `mlflow gc` does: they are deleted there, and
// nothing else removes a deleted experiment. Only a test that runs beside
// no other test of its server may call it.
func (s site) removeForGood(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		moved, err := s.admin.GetExperiment(t.Context(), id)
		if err != nil {
			t.Fatalf("the experiment %s, which the destroy of its workspace moved to the default workspace: %v", id, err)
		}
		if moved.Workspace != client.DefaultWorkspace {
			t.Fatalf("the experiment %s is in the workspace %q, want it moved to the default one", id, moved.Workspace)
		}
		if moved.LifecycleStage != client.StageDeleted {
			do(t, "delete the experiment that was moved", s.admin.DeleteExperiment(t.Context(), id))
		}
	}
	// The command takes the ids of several experiments with commas between.
	s.target.RemoveForGood(t, strings.Join(ids, ","))
	for _, id := range ids {
		if _, err := s.admin.GetExperiment(t.Context(), id); !client.IsNotFound(err) {
			t.Errorf("the experiment %s after its removal for good: %v, want it gone", id, err)
		}
	}
}

// said renders what a call of the second client returned, for the error of
// a check that also fails when the call succeeded with something else than
// the test expects.
func said(err error) string {
	if err == nil {
		return "and no error"
	}
	return err.Error()
}
