package provider_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const (
	experimentType    = "mlflow_experiment"
	experimentAddress = "mlflow_experiment.this"
)

// experimentBlock renders one mlflow_experiment resource.
func experimentBlock(label string, lines ...string) string {
	return block(experimentType, label, lines...)
}

// experiment is a configuration with the provider block and the one
// experiment most tests manage.
func (s site) experiment(name string, more ...string) string {
	return s.provider + experimentBlock("this", s.lines(name, more...)...)
}

// held is what a test expects the server to hold for an experiment.
type held struct {
	name string
	// tags are the tags Terraform manages. Tags of MLflow's own namespace
	// that are not listed are not looked at, on either side.
	tags map[string]string
	// untouched are tags the server has to hold and the state must not:
	// tags of MLflow's namespace that the provider is to leave alone.
	untouched map[string]string
	// gone are keys the server must not hold any more: tags of MLflow's
	// namespace that the provider managed and was to remove, which the
	// comparison of the managed tags does not look at.
	gone []string
	// location is the artifact location; empty accepts what the server
	// chose.
	location string
	// workspace is the workspace; empty stands for the one of the site.
	workspace string
}

// serverHolds is a state check with two halves. The server, asked through
// the second client for the id in the state, has to hold what the test
// expects; a provider that wrote nothing, or something else, fails here.
// And the state has to say what the server says, attribute by attribute.
func (s site) serverHolds(address string, want held) statecheck.StateCheck {
	return serverHolds{site: s, address: address, want: want}
}

type serverHolds struct {
	site    site
	address string
	want    held
}

func (c serverHolds) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	resp.Error = c.check(ctx, req.State)
}

func (c serverHolds) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	workspace := c.want.workspace
	if workspace == "" {
		workspace = c.site.workspace
	}
	id := fmt.Sprint(attributes["id"])
	onServer, err := c.site.in(workspace).GetExperiment(ctx, id)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the experiment %s of the state: %w", c.address, id, err)
	}

	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	// The server against what the test expects.
	differ("name on the server", onServer.Name, c.want.name)
	differ("lifecycle_stage on the server", onServer.LifecycleStage, client.StageActive)
	differ("workspace on the server", onServer.Workspace, workspace)
	if c.want.location != "" {
		differ("artifact_location on the server", onServer.ArtifactLocation, c.want.location)
	}
	differ("tags on the server", managed(onServer.Tags, c.want.tags), orEmpty(c.want.tags))
	for key, value := range c.want.untouched {
		if got, found := onServer.Tags[key]; !found || got != value {
			problems = append(problems, fmt.Sprintf("the tag %q on the server: %q (there: %t), want %q", key, got, found, value))
		}
	}
	for _, key := range c.want.gone {
		if got, found := onServer.Tags[key]; found {
			problems = append(problems, fmt.Sprintf("the tag %q on the server: %q, want it removed", key, got))
		}
	}

	// The state against the server.
	differ("id in the state", attributes["id"], onServer.ID)
	differ("name in the state", attributes["name"], onServer.Name)
	differ("artifact_location in the state", attributes["artifact_location"], onServer.ArtifactLocation)
	differ("lifecycle_stage in the state", attributes["lifecycle_stage"], onServer.LifecycleStage)
	differ("workspace in the state", attributes["workspace"], onServer.Workspace)
	differ("creation_time in the state", attributes["creation_time"], onServer.CreationTime)
	differ("tags in the state", stateTags(attributes["tags"]), managed(onServer.Tags, c.want.tags))
	if len(problems) > 0 {
		return fmt.Errorf("%s (experiment %s):\n  %s", c.address, id, strings.Join(problems, "\n  "))
	}
	return nil
}

// rememberID is a state check that copies the id of a resource into a
// variable of the test, for a later step that asks the server about the
// experiment.
func rememberID(address string, into *string) statecheck.StateCheck {
	return remembered{address: address, into: into}
}

type remembered struct {
	address string
	into    *string
}

func (c remembered) CheckState(_ context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	attributes, err := attributesOf(req.State, c.address)
	if err != nil {
		resp.Error = err
		return
	}
	id, found := attributes["id"].(string)
	if !found || id == "" {
		resp.Error = fmt.Errorf("%s has no id to remember", c.address)
		return
	}
	*c.into = id
}

// leftAsTombstone asks the server whether an experiment is what the
// provider leaves behind when it destroys one: deleted, under a name made
// of the one it had and its id.
func (s site) leftAsTombstone(ctx context.Context, workspace, id, name string) error {
	left, err := s.in(workspace).GetExperiment(ctx, id)
	if err != nil {
		return fmt.Errorf("the experiment %s after its destroy: %w", id, err)
	}
	if left.LifecycleStage != client.StageDeleted {
		return fmt.Errorf("the experiment %s is %q after its destroy, want %q", id, left.LifecycleStage, client.StageDeleted)
	}
	if want := tombstone(name, id); left.Name != want {
		return fmt.Errorf("the experiment %s is named %q after its destroy, want %q", id, left.Name, want)
	}
	return nil
}

// tombstoned is leftAsTombstone, and the name the experiment had is free
// again, which is what the rename before the delete is for.
func (s site) tombstoned(ctx context.Context, workspace, id, name string) error {
	if err := s.leftAsTombstone(ctx, workspace, id, name); err != nil {
		return err
	}
	holder, err := s.in(workspace).GetExperimentByName(ctx, name)
	switch {
	case err == nil:
		return fmt.Errorf("the name %q is not free after the destroy of the experiment %s: the experiment %s holds it",
			name, id, holder.ID)
	case !client.IsNotFound(err):
		return fmt.Errorf("the name %q after the destroy of the experiment %s: %w", name, id, err)
	}
	return nil
}

// tombstone works out the name of a destroyed experiment on its own, not
// with the function under test: the name and "-deleted-<id>", and of the
// name only as much as leaves the whole within 256 characters.
func tombstone(name, id string) string {
	suffix := "-deleted-" + id
	if keep := 256 - len(suffix); len(name) > keep {
		name = name[:keep]
	}
	return name + suffix
}

// checkDestroyed is the CheckDestroy of the tests: every experiment of the
// last state has to be a tombstone on the server.
func (s site) checkDestroyed(state *terraform.State) error {
	checked := 0
	for address, resource := range state.RootModule().Resources {
		if resource.Type != experimentType {
			continue
		}
		attributes := resource.Primary.Attributes
		if err := s.tombstoned(context.Background(), attributes["workspace"], resource.Primary.ID, attributes["name"]); err != nil {
			return fmt.Errorf("%s: %w", address, err)
		}
		checked++
	}
	if checked == 0 {
		return errors.New("the last state holds no experiment, so the destroy was not checked")
	}
	return nil
}

// experimentWithID asks the server for an experiment by its id.
func (s site) experimentWithID(t *testing.T, id string) client.Experiment {
	t.Helper()
	found, err := s.server().GetExperiment(t.Context(), id)
	if err != nil {
		t.Fatalf("the experiment %s on the server: %v", id, err)
	}
	return found
}

// idOf asks the server for the id of an experiment by its name.
func (s site) idOf(t *testing.T, name string) string {
	t.Helper()
	found, err := s.server().GetExperimentByName(t.Context(), name)
	if err != nil {
		t.Fatalf("the experiment %q on the server: %v", name, err)
	}
	return found.ID
}

// create makes an experiment behind Terraform's back, and puts it out of
// the way when the test is over, so that the servers of a lane can serve a
// second run of the suite.
func (s site) create(t *testing.T, name string) string {
	t.Helper()
	server := s.server()
	id, err := server.CreateExperiment(t.Context(), name, "", nil)
	if err != nil {
		t.Fatalf("create the experiment %q behind Terraform's back: %v", name, err)
	}
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		left, err := server.GetExperiment(cleanup, id)
		if err != nil || left.LifecycleStage != client.StageActive {
			// Gone with its workspace, removed for good, or deleted by
			// the test or by Terraform.
			return
		}
		// As the provider destroys: renamed first, so that the name, which
		// may be the fixed one of an example, is free for the next run.
		if err := server.RenameExperiment(cleanup, id, tombstone(left.Name, id)); err != nil {
			t.Errorf("rename the experiment %s (%q): %v", id, left.Name, err)
		}
		if err := server.DeleteExperiment(cleanup, id); err != nil {
			t.Errorf("delete the experiment %s (%q): %v", id, left.Name, err)
		}
	})
	return id
}
