package provider_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const (
	modelType    = "mlflow_registered_model"
	modelAddress = "mlflow_registered_model.this"
	aliasType    = "mlflow_registered_model_alias"
	aliasAddress = "mlflow_registered_model_alias.this"

	// versionSource is where the versions of the tests claim to keep their
	// files. Every tested release accepts a source in an object store
	// without a run, and fetches nothing from it.
	versionSource = "s3://bucket/path/model"
)

var creationTimestampPath = tfjsonpath.New("creation_timestamp")

// model is a configuration with the provider block and the one registered
// model most tests manage.
func (s site) model(name string, more ...string) string {
	return s.provider + block(modelType, "this", s.lines(name, more...)...)
}

// heldModel is what a test expects the server to hold for a registered
// model.
type heldModel struct {
	name        string
	description string
	// tags are the tags Terraform manages. Tags of MLflow's own namespace
	// that are not listed are not looked at, on either side.
	tags map[string]string
	// untouched are tags the server has to hold and the state must not.
	untouched map[string]string
	// gone are keys the server must not hold any more.
	gone []string
	// latest is the highest version of the model; zero for none.
	latest int64
	// aliases are the aliases of the model, each with its version.
	aliases map[string]int64
	// workspace is the workspace; empty stands for the one of the site.
	workspace string
}

// modelIs is a state check with two halves, like serverHolds for an
// experiment. The server, asked through the second client for the name in
// the state, has to hold what the test expects; and the state has to say
// what the server says, attribute by attribute.
func (s site) modelIs(address string, want heldModel) statecheck.StateCheck {
	return modelIs{site: s, address: address, want: want}
}

type modelIs struct {
	site    site
	address string
	want    heldModel
}

func (c modelIs) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	resp.Error = c.check(ctx, req.State)
}

func (c modelIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	workspace := c.want.workspace
	if workspace == "" {
		workspace = c.site.workspace
	}
	name := fmt.Sprint(attributes["name"])
	onServer, err := c.site.in(workspace).GetRegisteredModel(ctx, name)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the registered model %q of the state: %w", c.address, name, err)
	}

	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	// The server against what the test expects.
	differ("name on the server", onServer.Name, c.want.name)
	differ("description on the server", onServer.Description, c.want.description)
	differ("tags on the server", managed(onServer.Tags, c.want.tags), orEmpty(c.want.tags))
	differ("newest version on the server", onServer.LatestVersion, c.want.latest)
	differ("aliases on the server", onServer.Aliases, orNone(c.want.aliases))
	if onServer.IsPrompt() {
		problems = append(problems, "the server takes the model for a prompt")
	}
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

	// The state against the server. A model without a description has
	// none in the state either: null, not an empty string.
	var description any
	if onServer.Description != "" {
		description = onServer.Description
	}
	differ("name in the state", attributes["name"], onServer.Name)
	differ("description in the state", attributes["description"], description)
	differ("workspace in the state", attributes["workspace"], workspace)
	differ("creation_timestamp in the state", attributes["creation_timestamp"], onServer.CreationTimestamp)
	differ("tags in the state", stateTags(attributes["tags"]), managed(onServer.Tags, c.want.tags))
	if _, found := attributes["id"]; found {
		problems = append(problems, "the state has an id, which a registered model does not have")
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s (registered model %q):\n  %s", c.address, name, strings.Join(problems, "\n  "))
	}
	return nil
}

func orNone(aliases map[string]int64) map[string]int64 {
	if aliases == nil {
		return map[string]int64{}
	}
	return aliases
}

// modelNamed asks the server for a registered model of the site.
func (s site) modelNamed(t *testing.T, name string) client.RegisteredModel {
	t.Helper()
	found, err := s.server().GetRegisteredModel(t.Context(), name)
	if err != nil {
		t.Fatalf("the registered model %q on the server: %v", name, err)
	}
	return found
}

// modelGone asks the server whether a name is free of models.
func (s site) modelGone(ctx context.Context, workspace, name string) error {
	found, err := s.in(workspace).GetRegisteredModel(ctx, name)
	switch {
	case err == nil:
		return fmt.Errorf("the registered model %q is still on the server: %+v", name, found)
	case !client.IsNotFound(err):
		return fmt.Errorf("the registered model %q on the server: %w", name, err)
	}
	return nil
}

// modelsDestroyed is the CheckDestroy of the tests of the registry: no
// registered model of the last state is left on the server, and no alias
// of it.
func (s site) modelsDestroyed(state *terraform.State) error {
	ctx := context.Background()
	checked := 0
	for address, resource := range state.RootModule().Resources {
		if strings.HasPrefix(address, "data.") {
			// A data source has the type of the resource it reads.
			continue
		}
		attributes := resource.Primary.Attributes
		switch resource.Type {
		case modelType:
			if err := s.modelGone(ctx, attributes["workspace"], attributes["name"]); err != nil {
				return fmt.Errorf("%s: %w", address, err)
			}
		case aliasType:
			if err := s.aliasGone(ctx, attributes["workspace"], attributes["name"], attributes["alias"]); err != nil {
				return fmt.Errorf("%s: %w", address, err)
			}
		default:
			continue
		}
		checked++
	}
	if checked == 0 {
		return errors.New("the last state holds neither a registered model nor an alias, so the destroy was not checked")
	}
	return nil
}

// aliasGone asks the server whether a model, if it is still there, is
// without an alias.
func (s site) aliasGone(ctx context.Context, workspace, name, alias string) error {
	model, err := s.in(workspace).GetRegisteredModel(ctx, name)
	switch {
	case client.IsNotFound(err):
		return nil
	case err != nil:
		return fmt.Errorf("the registered model %q on the server: %w", name, err)
	}
	if version, found := model.Aliases[alias]; found {
		return fmt.Errorf("the registered model %q still has the alias %q, for version %d", name, alias, version)
	}
	return nil
}

// createModel makes a registered model behind Terraform's back, as the
// user given, and removes it when the test is over if it is still there,
// so that the servers of a lane can serve a second run of the suite.
func (s site) createModel(t *testing.T, as *client.Client, name, description string, tags map[string]string) client.RegisteredModel {
	t.Helper()
	created, err := as.CreateRegisteredModel(t.Context(), name, description, tags)
	if err != nil {
		t.Fatalf("create the registered model %q behind Terraform's back: %v", name, err)
	}
	s.removeModelAfter(t, name)
	return created
}

// removeModelAfter removes a registered model of the site when the test is
// over, whoever made it, if it is still there.
func (s site) removeModelAfter(t *testing.T, name string) {
	t.Helper()
	server := s.server()
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		// Gone with its workspace, or destroyed by Terraform or the test.
		if err := server.DeleteRegisteredModel(cleanup, name); err != nil && !client.IsNotFound(err) &&
			!client.IsWorkspaceMissing(err) {
			t.Errorf("delete the registered model %q: %v", name, err)
		}
	})
}

// createVersions adds versions to a registered model of the site and
// returns the number of the last one.
func (s site) createVersions(t *testing.T, name string, count int) int64 {
	t.Helper()
	var last int64
	for range count {
		version, err := s.server().CreateModelVersion(t.Context(), name, versionSource)
		if err != nil {
			t.Fatalf("create a version of the registered model %q: %v", name, err)
		}
		last = version.Version
	}
	return last
}

// modelWithVersions makes, behind Terraform's back, a registered model
// that belongs to the user the provider is, with versions 1 to count.
func (s site) modelWithVersions(t *testing.T, name string, count int) {
	t.Helper()
	s.createModel(t, s.asOwner(), name, "", nil)
	if got := s.createVersions(t, name, count); got != int64(count) {
		t.Fatalf("the newest version of the new registered model %q is %d, want %d", name, got, count)
	}
}

// heldAlias is what a test expects the server to hold for an alias.
type heldAlias struct {
	name    string
	alias   string
	version int64
	// workspace is the workspace; empty stands for the one of the site.
	workspace string
}

// aliasIs is a state check with two halves: the server holds the alias
// the test expects, pointing to a version that exists, and the state says
// what the server says.
func (s site) aliasIs(address string, want heldAlias) statecheck.StateCheck {
	return aliasIs{site: s, address: address, want: want}
}

type aliasIs struct {
	site    site
	address string
	want    heldAlias
}

func (c aliasIs) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	resp.Error = c.check(ctx, req.State)
}

func (c aliasIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	workspace := c.want.workspace
	if workspace == "" {
		workspace = c.site.workspace
	}
	server := c.site.in(workspace)
	model, err := server.GetRegisteredModel(ctx, c.want.name)
	if err != nil {
		return fmt.Errorf("%s: the registered model %q on the server: %w", c.address, c.want.name, err)
	}
	version, found := model.Aliases[c.want.alias]
	if !found || version != c.want.version {
		return fmt.Errorf("%s: the registered model %q has the aliases %v on the server, want %q for version %d",
			c.address, c.want.name, model.Aliases, c.want.alias, c.want.version)
	}
	if _, err := server.GetModelVersion(ctx, c.want.name, version); err != nil {
		return fmt.Errorf("%s: the version %d the alias points to: %w", c.address, version, err)
	}
	got := fmt.Sprintf("name %v, alias %v, version %v, workspace %v",
		attributes["name"], attributes["alias"], attributes["version"], attributes["workspace"])
	want := fmt.Sprintf("name %s, alias %s, version %d, workspace %s", c.want.name, c.want.alias, version, workspace)
	if got != want {
		return fmt.Errorf("%s: the state has\n  %s\nand the server\n  %s", c.address, got, want)
	}
	if _, found := attributes["id"]; found {
		return fmt.Errorf("%s: the state has an id, which an alias does not have", c.address)
	}
	return nil
}

// aliasesOf asks the server for the aliases of a registered model of the
// site.
func (s site) aliasesOf(t *testing.T, name string) map[string]int64 {
	t.Helper()
	return maps.Clone(s.modelNamed(t, name).Aliases)
}
