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

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const (
	experimentType    = "mlflow_experiment"
	experimentAddress = "mlflow_experiment.this"
)

// place is where a test of an experiment runs: a server, who the provider
// is to it, and a workspace. The resource has to behave the same in all of
// them, and each has a way of its own to go wrong: the auth app answers
// in plain text, a user who is not an administrator owns only what it
// created, and with workspaces every call has to name the right one.
type place struct {
	name   string
	server acctest.Server
	// nonAdmin runs the provider as a user who is not an administrator.
	nonAdmin bool
	// ownWorkspace puts the experiment in a workspace made for the test,
	// named by the resource; otherwise it is in the default workspace,
	// named by nobody.
	ownWorkspace bool
}

// experimentPlaces returns every place an experiment can be managed in,
// grouped by server. They all run side by side: a test that needs a server
// to itself, as the one that removes an experiment for good does, names a
// single place for it.
func experimentPlaces() map[acctest.Server][]place {
	return map[acctest.Server][]place{
		acctest.Plain: {{name: "plain", server: acctest.Plain}},
		acctest.Auth: {
			{name: "admin", server: acctest.Auth},
			{name: "non-admin", server: acctest.Auth, nonAdmin: true},
		},
		acctest.AuthWS: {
			{name: "default-workspace", server: acctest.AuthWS},
			{name: "own-workspace", server: acctest.AuthWS, ownWorkspace: true},
		},
	}
}

// everywhere runs a test in every place.
func everywhere(t *testing.T, test func(t *testing.T, s site)) {
	t.Helper()
	inPlaces(t, experimentPlaces(), test)
}

// inPlaces runs a test in the places given, all of them in parallel.
func inPlaces(t *testing.T, places map[acctest.Server][]place, test func(t *testing.T, s site)) {
	t.Helper()
	for server, onServer := range places {
		t.Run(string(server), func(t *testing.T) {
			// Decided before the test pauses to run in parallel, so that a
			// lane without the server skips here and a lane with a broken
			// one fails here.
			target := acctest.Use(t, server)
			t.Parallel()
			for _, where := range onServer {
				t.Run(where.name, func(t *testing.T) {
					// What Terraform does to a server anyway: its writes
					// arrive at the same moment.
					t.Parallel()
					test(t, where.open(t, target))
				})
			}
		})
	}
}

// site is a place made ready for one test.
type site struct {
	target acctest.Target
	// provider is the provider block of the test's configuration.
	provider string
	// admin is the second client, as the administrator where the server
	// has one, in no workspace.
	admin *client.Client
	// workspace is where the experiments of the test live. It is what the
	// server has to report for them.
	workspace string
	// named says that the resource names the workspace itself.
	named bool
	// nonAdmin says that the provider is a user who is not an
	// administrator, while the second client is one.
	nonAdmin bool
}

func (p place) open(t *testing.T, target acctest.Target) site {
	t.Helper()
	s := site{
		target:    target,
		provider:  target.ProviderConfig(),
		admin:     target.Client(t),
		workspace: client.DefaultWorkspace,
		nonAdmin:  p.nonAdmin,
	}
	if p.nonAdmin {
		username, password := target.User(t)
		s.provider = target.ProviderConfigAs(username, password)
	}
	if p.ownWorkspace {
		s.workspace = target.Workspace(t)
		s.named = true
	}
	return s
}

// in returns the second client for a workspace of the server. On a server
// without workspaces there is nothing to choose.
func (s site) in(workspace string) *client.Client {
	if !s.target.Server.HasWorkspaces() {
		return s.admin
	}
	return s.admin.InWorkspace(workspace)
}

// server is the second client where the experiments of the test live.
func (s site) server() *client.Client {
	return s.in(s.workspace)
}

// resourceBlock renders one mlflow_experiment resource.
func resourceBlock(label string, lines ...string) string {
	return fmt.Sprintf("resource %q %q {\n  %s\n}\n", experimentType, label, strings.Join(lines, "\n  "))
}

// lines returns the attributes of an experiment of this site: the name,
// the workspace where the site names one, and what the test adds.
func (s site) lines(name string, more ...string) []string {
	all := []string{fmt.Sprintf("name = %q", name)}
	if s.named {
		all = append(all, fmt.Sprintf("workspace = %q", s.workspace))
	}
	return append(all, more...)
}

// experiment is a configuration with the provider block and the one
// experiment most tests manage.
func (s site) experiment(name string, more ...string) string {
	return s.provider + resourceBlock("this", s.lines(name, more...)...)
}

// importID returns the import ID of an experiment as the docs give it: the
// id, with the workspace in front where the experiment is not in the one
// the provider works in.
func (s site) importID(id string) string {
	if s.named {
		return s.workspace + "/" + id
	}
	return id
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

// attributesOf returns the attributes of a resource of the root module.
func attributesOf(state *tfjson.State, address string) (map[string]any, error) {
	if state == nil || state.Values == nil || state.Values.RootModule == nil {
		return nil, errors.New("the state is empty")
	}
	for _, resource := range state.Values.RootModule.Resources {
		if resource.Address == address {
			return resource.AttributeValues, nil
		}
	}
	return nil, fmt.Errorf("the state has no %s", address)
}

// managed leaves out the tags of MLflow's namespace that the test does not
// expect: the provider leaves them alone, and so does the comparison.
func managed(onServer, expected map[string]string) map[string]string {
	kept := map[string]string{}
	for key, value := range onServer {
		if _, wanted := expected[key]; wanted || !strings.HasPrefix(key, "mlflow.") {
			kept[key] = value
		}
	}
	return kept
}

func orEmpty(tags map[string]string) map[string]string {
	if tags == nil {
		return map[string]string{}
	}
	return tags
}

// stateTags reads the tags of a state, where no tags are null.
func stateTags(value any) map[string]string {
	tags := map[string]string{}
	elements, _ := value.(map[string]any)
	for key, element := range elements {
		tags[key] = fmt.Sprint(element)
	}
	return tags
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

// do fails the test when something done behind Terraform's back fails.
func do(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}
