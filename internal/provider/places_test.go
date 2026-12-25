package provider_test

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// place is where a test of a resource runs: a server, who the provider is
// to it, and a workspace. A resource has to behave the same in all of
// them, and each has a way of its own to go wrong: the auth app answers
// in plain text, a user who is not an administrator owns only what it
// created, and with workspaces every call has to name the right one.
type place struct {
	name   string
	server acctest.Server
	// nonAdmin runs the provider as a user who is not an administrator.
	nonAdmin bool
	// manager gives that user, on a server with workspaces, the role with
	// which it may manage the workspace of the test, and not the one of a
	// member.
	manager bool
	// ownWorkspace puts the objects of the test in a workspace made for
	// it, named by the resource; otherwise they are in the default
	// workspace, named by nobody.
	ownWorkspace bool
}

// allPlaces returns every place an experiment, a registered model or an
// alias can be managed in, grouped by server. They all run side by side: a
// test that needs a server to itself, as the one that removes an
// experiment for good does, names a single place for it.
func allPlaces() map[acctest.Server][]place {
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

// asAdministrator returns the places of allPlaces where the provider is not a
// user without administrator rights: the ones a webhook can be managed in.
func asAdministrator() map[acctest.Server][]place {
	places := allPlaces()
	for server, onServer := range places {
		places[server] = slices.DeleteFunc(onServer, func(where place) bool { return where.nonAdmin })
	}
	return places
}

// onePlaceEach returns, of places, the last one of each server: the one that
// asks the most, such as a workspace of the test's own.
func onePlaceEach(places map[acctest.Server][]place) map[acctest.Server][]place {
	one := map[acctest.Server][]place{}
	for server, onServer := range places {
		one[server] = onServer[len(onServer)-1:]
	}
	return one
}

// asMember is one more place: the server with workspaces, for a user who is
// not an administrator and has the role of a member in a workspace of the
// test's own. It is none of allPlaces. The basic-auth app refuses such a
// user to read what does not exist, or what belongs to somebody else, so
// the steps that end with "it is gone" everywhere else end with a refusal
// there: the tests of this place say what a refusal leaves to do.
func asMember() map[acctest.Server][]place {
	return map[acctest.Server][]place{
		acctest.AuthWS: {{name: "member", server: acctest.AuthWS, nonAdmin: true, ownWorkspace: true}},
	}
}

// everywhereAndAsMember is everywhere for a test whose steps go the same
// way for a member of a workspace.
func everywhereAndAsMember(t *testing.T, test func(t *testing.T, s site)) {
	t.Helper()
	t.Parallel()
	places := allPlaces()
	places[acctest.AuthWS] = append(places[acctest.AuthWS], asMember()[acctest.AuthWS]...)
	inPlaces(t, places, test)
}

// everywhere runs a test in every place, side by side with the other tests
// that do: a run waits for the servers, each of which has one worker, and
// one test alone does not keep all of them busy. Such a test starts when
// the tests that run one after another are through, so it is never beside
// a test that needs a server to itself.
func everywhere(t *testing.T, test func(t *testing.T, s site)) {
	t.Helper()
	t.Parallel()
	inPlaces(t, allPlaces(), test)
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
	// owner is the second client as the user the provider is, in no
	// workspace: what it creates behind Terraform's back belongs to that
	// user, as what the provider creates does. It is the administrator
	// unless the provider is a user who is not one.
	owner *client.Client
	// workspace is where the objects of the test live. It is what the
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
	s.owner = s.admin
	if p.ownWorkspace {
		s.workspace = target.Workspace(t)
		s.named = true
	}
	if p.nonAdmin {
		var username, password string
		switch {
		case p.manager:
			username, password = target.Manager(t, s.workspace)
		case target.Server.HasWorkspaces():
			// Without a role in a workspace such a user can do nothing.
			username, password = target.Member(t, s.workspace)
		default:
			username, password = target.User(t)
		}
		s.provider = target.ProviderConfigAs(username, password)
		owner, err := client.New(client.Config{
			TrackingURI: target.URL, Username: username, Password: password,
			MaxRetries: client.DefaultMaxRetries, ProviderVersion: "acctest-check",
		})
		if err != nil {
			t.Fatalf("second client for the user %q: %v", username, err)
		}
		s.owner = owner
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

// server is the second client where the objects of the test live.
func (s site) server() *client.Client {
	return s.in(s.workspace)
}

// asOwner is the second client where the objects of the test live, as the
// user the provider is.
func (s site) asOwner() *client.Client {
	if !s.target.Server.HasWorkspaces() {
		return s.owner
	}
	return s.owner.InWorkspace(s.workspace)
}

// block renders one resource.
func block(resourceType, label string, lines ...string) string {
	return fmt.Sprintf("resource %q %q {\n  %s\n}\n", resourceType, label, strings.Join(lines, "\n  "))
}

// dataBlock renders one data source that looks something up by one
// argument. Where the site puts its objects in a workspace of their own,
// the data source names it.
func (s site) dataBlock(dataType, label, argument string) string {
	lines := []string{argument}
	if s.named {
		lines = append(lines, fmt.Sprintf("workspace = %q", s.workspace))
	}
	return fmt.Sprintf("data %q %q {\n  %s\n}\n", dataType, label, strings.Join(lines, "\n  "))
}

// lines returns the attributes of an object of this site that has a name:
// the name, the workspace where the site names one, and what the test
// adds.
func (s site) lines(name string, more ...string) []string {
	all := []string{fmt.Sprintf("name = %q", name)}
	if s.named {
		all = append(all, fmt.Sprintf("workspace = %q", s.workspace))
	}
	return append(all, more...)
}

// importID returns an import ID as the docs give it: with the workspace
// in front where the object is not in the one the provider works in.
func (s site) importID(id string) string {
	if s.named {
		return s.workspace + "/" + id
	}
	return id
}

// hasWorkspaces is the SkipFunc of a step that is about a server without
// workspaces: every other server leaves the step out.
func (s site) hasWorkspaces() (bool, error) {
	return s.target.Server.HasWorkspaces(), nil
}

// plans is a plan check: the plan does exactly this to the resource.
func plans(address string, action plancheck.ResourceActionType) []plancheck.PlanCheck {
	return []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, action)}
}

// attributesOf returns the attributes of a resource of the root module.
func attributesOf(state *tfjson.State, address string) (map[string]any, error) {
	if state == nil || state.Values == nil || state.Values.RootModule == nil {
		return nil, errors.New("the state is empty")
	}
	for _, entry := range state.Values.RootModule.Resources {
		if entry.Address == address {
			return entry.AttributeValues, nil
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

// preApply puts plan checks where a step checks the plan it is about to
// apply.
func preApply(checks []plancheck.PlanCheck) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: checks}
}

// printedImportID is the import ID the provider prints in an error: on a
// server with workspaces always with the workspace, because the provider
// cannot know which one the command will be run for.
func (s site) printedImportID(id string) string {
	if s.target.Server.HasWorkspaces() {
		return s.workspace + "/" + id
	}
	return id
}

// inAnyOrder matches an output that holds every one of the patterns,
// whichever comes first.
func inAnyOrder(patterns ...string) *regexp.Regexp {
	var orders []string
	var arrange func(done, left []string)
	arrange = func(done, left []string) {
		if len(left) == 0 {
			orders = append(orders, strings.Join(done, ".*"))
			return
		}
		for i, next := range left {
			rest := append(append([]string{}, left[:i]...), left[i+1:]...)
			arrange(append(append([]string{}, done...), next), rest)
		}
	}
	arrange(nil, patterns)
	return regexp.MustCompile("(?s)" + strings.Join(orders, "|"))
}

// planCheck is a plan check that only does something, at the point of a
// step where plan checks run.
type planCheck func()

func (do planCheck) CheckPlan(context.Context, plancheck.CheckPlanRequest, *plancheck.CheckPlanResponse) {
	do()
}

// do fails the test when something done behind Terraform's back fails.
func do(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}
