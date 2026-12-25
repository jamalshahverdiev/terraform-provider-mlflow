package provider_test

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"text/template"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// releasedConfiguration has every resource and data source of the last
// release (acctest.LastRelease). Between its blocks, every attribute which
// that release lets a configuration set is set, the members of an object
// inside an attribute included, and each resource that has attributes a
// configuration may leave out is there a second time without any of them: a
// default that changes shows in a configuration that leaves the attribute
// out, and in no other. The test holds both to what the installed release
// says it takes (covers), and a test of the repository holds the blocks to
// the changelog: a resource that a release brought and that is not here
// fails it.
//
// The lines that depend on the place are filled in: the workspace where the
// place has one, and the artifact location where the server takes one. So
// are the two that depend on the release of the server: the scope of the
// budget policy and its target, which released.scoped says more about.
//
// The last part, from the workspaces on, is in the configuration of a place
// whose server runs the basic-auth app with workspaces, and in no other
// (released.on): a server without them refuses the plan of each of these
// blocks. What is where is chosen so that every attribute is set once and
// left out once. The workspace that sets everything is deleted with what it
// holds, and has a role, which names it by a reference; the bare role names
// no workspace and is in the one of the provider, the default one. One
// permission of a single user names the workspace of the place, where its
// model is, and the other names none.
//
// The bare user has an import block, and is the one resource here that the
// release does not create: a user without a password is one that was
// imported, and the plan refuses to create one. The test makes that user
// behind Terraform's back. Both CLIs take the import block for a resource
// that is in the state as nothing to do, so the same configuration plans
// nothing afterwards.
//
// One data source reads a secret that the test made behind Terraform's back,
// without a value. The provider creates no such secret, and it is the one
// object whose keys are an empty set in a state: a provider that wrote null
// there would show nowhere else. Another reads the endpoint that leaves out
// all it may: what a data source writes for a setting that an endpoint does
// not have is in no state of an endpoint that has them all. The data sources
// of the bare role and of the bare workspace are here for the same.
//
// Every data source that reads an object of the configuration refers to its
// resource, and the two whose answer other resources decide name those in a
// depends_on: the permissions of the role, and the workspaces of the list.
// A data source without either is read while the release plans, before
// anything is created, and the refresh of the working tree would then find
// more than the state of the release has.
//
// The two permissions of the role are added in an order, which a depends_on
// of the one on the other gives: the one that the data source of the role
// lists first is added last. SQLite, which both places keep their data in,
// returns them as they were added, and the CLI would otherwise add them side
// by side. Added the other way round, the order of the server is the one the
// data source promises, and a provider that listed them as the server does
// would write the state of the release.
//
// Nothing here is called: no endpoint gets a request, so no server calls a
// model with one of the secrets.
const releasedConfiguration = `
resource "mlflow_experiment" "this" {
  name          = "{{.Name}}"
  force_destroy = true
  {{.Location}}
  {{.Workspace}}

  tags = {
    team                  = "a"
    empty                 = ""
    "mlflow.note.content" = "Written by the last release."
  }
}

resource "mlflow_registered_model" "this" {
  name          = "{{.Name}}"
  description   = "Written by the last release."
  force_destroy = true
  {{.Workspace}}

  tags = {
    stage = "test"
    empty = ""
  }
}

resource "mlflow_registered_model_alias" "this" {
  name    = "{{.Versioned}}"
  alias   = "champion"
  version = 2
  {{.Workspace}}
}

resource "mlflow_webhook" "this" {
  name        = "{{.Name}}"
  description = "Written by the last release."
  url         = "{{.URL}}"
  status      = "DISABLED"
  {{.Workspace}}

  events = [
    { entity = "BUDGET_POLICY", action = "EXCEEDED" },
    { entity = "PROMPT_ALIAS", action = "DELETED" },
  ]

  secret_wo         = "{{.Secret}}"
  secret_wo_version = 3
}

resource "mlflow_gateway_secret" "this" {
  name         = "{{.Name}}"
  llm_provider = "openai"
  {{.Workspace}}

  auth_config = {
    auth_mode = "api_key"
    empty     = ""
  }

  secret_value_wo         = { api_key = "{{.Key}}" }
  secret_value_wo_version = 3
}

resource "mlflow_gateway_model_definition" "this" {
  name         = "{{.Name}}"
  secret_id    = mlflow_gateway_secret.this.id
  llm_provider = "openai"
  model_name   = "gpt-4o-mini"
  {{.Workspace}}
}

resource "mlflow_gateway_endpoint" "this" {
  name             = "{{.Name}}"
  routing_strategy = "REQUEST_BASED_TRAFFIC_SPLIT"
  usage_tracking   = true
  experiment_id    = mlflow_experiment.this.id
  {{.Workspace}}

  models = [
    { model_definition_id = mlflow_gateway_model_definition.this.id, linkage_type = "PRIMARY", weight = 0.7 },
    { model_definition_id = mlflow_gateway_model_definition.this.id, linkage_type = "FALLBACK", fallback_order = 1 },
  ]

  fallback = { strategy = "SEQUENTIAL", max_attempts = 2 }

  tags = {
    team  = "a"
    empty = ""
  }
}

resource "mlflow_gateway_budget_policy" "this" {
  budget_amount  = 1250.75
  budget_unit    = "USD"
  duration_unit  = "WEEKS"
  duration_value = 2
  target_scope   = "{{.Scope}}"
  {{.Target}}
  budget_action  = "REJECT"
  {{.Workspace}}
}

resource "mlflow_experiment" "bare" {
  name = "{{.Name}}-bare"
}

resource "mlflow_registered_model" "bare" {
  name = "{{.Name}}-bare"
}

resource "mlflow_webhook" "bare" {
  name   = "{{.Name}}-bare"
  url    = "{{.URL}}"
  events = [{ entity = "BUDGET_POLICY", action = "EXCEEDED" }]
}

resource "mlflow_gateway_secret" "bare" {
  name                    = "{{.Name}}-bare"
  secret_value_wo         = { api_key = "{{.BareKey}}" }
  secret_value_wo_version = 1
}

resource "mlflow_gateway_model_definition" "bare" {
  name         = "{{.Name}}-bare"
  secret_id    = mlflow_gateway_secret.bare.id
  llm_provider = "openai"
  model_name   = "gpt-4o"
}

resource "mlflow_gateway_endpoint" "bare" {
  name   = "{{.Name}}-bare"
  models = [{ model_definition_id = mlflow_gateway_model_definition.bare.id, linkage_type = "PRIMARY" }]
}

resource "mlflow_gateway_budget_policy" "bare" {
  budget_amount  = 100
  duration_unit  = "DAYS"
  duration_value = 1
  target_scope   = "GLOBAL"
  budget_action  = "ALERT"
}

data "mlflow_experiment" "this" {
  name = mlflow_experiment.this.name
  {{.Workspace}}
}

data "mlflow_experiment" "by_id" {
  id = mlflow_experiment.this.id
  {{.Workspace}}
}

data "mlflow_registered_model" "this" {
  name = mlflow_registered_model_alias.this.name
  {{.Workspace}}
}

data "mlflow_server" "this" {}

data "mlflow_gateway_secret" "this" {
  name = mlflow_gateway_secret.this.name
  {{.Workspace}}
}

data "mlflow_gateway_secret" "by_id" {
  id = mlflow_gateway_secret.this.id
  {{.Workspace}}
}

data "mlflow_gateway_secret" "without_value" {
  name = "{{.Name}}-without-value"
  {{.Workspace}}
}

data "mlflow_gateway_model_definition" "this" {
  name = mlflow_gateway_model_definition.this.name
  {{.Workspace}}
}

data "mlflow_gateway_model_definition" "by_id" {
  id = mlflow_gateway_model_definition.this.id
  {{.Workspace}}
}

data "mlflow_gateway_endpoint" "this" {
  name = mlflow_gateway_endpoint.this.name
  {{.Workspace}}
}

data "mlflow_gateway_endpoint" "by_id" {
  id = mlflow_gateway_endpoint.this.id
  {{.Workspace}}
}

data "mlflow_gateway_endpoint" "bare" {
  id = mlflow_gateway_endpoint.bare.id
}
{{if .Access}}
resource "mlflow_workspace" "this" {
  name                  = "{{.FullWorkspace}}"
  description           = "Written by the last release."
  default_artifact_root = "s3://tfacc-artifacts/{{.FullWorkspace}}"
  delete_mode           = "CASCADE"
}

resource "mlflow_workspace" "bare" {
  name = "{{.BareWorkspace}}"
}

resource "mlflow_user" "this" {
  username            = "{{.User}}"
  password_wo         = "{{.Password}}"
  password_wo_version = 3
  is_admin            = true
}

import {
  to = mlflow_user.bare
  id = "{{.BareUser}}"
}

resource "mlflow_user" "bare" {
  username = "{{.BareUser}}"
}

resource "mlflow_role" "this" {
  name        = "{{.Name}}"
  description = "Written by the last release."
  workspace   = mlflow_workspace.this.name
}

resource "mlflow_role" "bare" {
  name = "{{.Name}}-bare"
}

resource "mlflow_role_permission" "this" {
  role_id          = mlflow_role.this.id
  resource_type    = "registered_model"
  resource_pattern = "*"
  permission       = "EDIT"

  depends_on = [mlflow_role_permission.member]
}

resource "mlflow_role_permission" "member" {
  role_id          = mlflow_role.this.id
  resource_type    = "workspace"
  resource_pattern = "*"
  permission       = "USE"
}

resource "mlflow_role_assignment" "this" {
  username = mlflow_user.this.username
  role_id  = mlflow_role.this.id
}

resource "mlflow_user_permission" "this" {
  username         = mlflow_user.this.username
  resource_type    = "registered_model"
  resource_pattern = mlflow_registered_model.this.name
  permission       = "READ"
  {{.Workspace}}
}

resource "mlflow_user_permission" "bare" {
  username         = mlflow_user.bare.username
  resource_type    = "registered_model"
  resource_pattern = mlflow_registered_model.bare.name
  permission       = "EDIT"
}

data "mlflow_role" "this" {
  name      = mlflow_role.this.name
  workspace = mlflow_role.this.workspace

  depends_on = [mlflow_role_permission.this, mlflow_role_permission.member]
}

data "mlflow_role" "bare" {
  name = mlflow_role.bare.name
}

data "mlflow_user" "this" {
  username = mlflow_user.this.username
}

data "mlflow_workspace" "this" {
  name = mlflow_workspace.this.name
}

data "mlflow_workspace" "bare" {
  name = mlflow_workspace.bare.name
}

data "mlflow_workspaces" "this" {
  depends_on = [mlflow_workspace.this, mlflow_workspace.bare]
}
{{end}}`

// released is what releasedConfiguration is filled in with.
type released struct {
	// Name is the name of everything that has one, and Versioned the model
	// of the alias, which has versions.
	Name, Versioned string
	URL, Secret     string
	// Key and BareKey are the values of the two gateway secrets.
	Key, BareKey string
	// Scope is the scope of the budget policy that sets everything.
	Scope string
	// Workspace, Location and Target are whole lines, or empty.
	Workspace, Location, Target string
	// Access says that the configuration has its last part: the workspaces,
	// the users, the roles and what the users hold.
	Access bool
	// FullWorkspace and BareWorkspace are the two workspaces of that part.
	FullWorkspace, BareWorkspace string
	// User is the user that the release creates, with Password, and BareUser
	// the one that it imports.
	User, Password, BareUser string
	// BarePassword is in no configuration: the user of the import was
	// created with it, and has to log in with it afterwards.
	BarePassword string
}

// on fills in what depends on the server of a place: whether the
// configuration has the workspaces, the users, the roles and what the users
// hold. They need the basic-auth app and a server that runs with workspaces,
// and the plan of each of them is an error on a server without. The
// configuration is held to all the release takes over what the places apply
// between them (covers), so a place that leaves the part out leaves it to
// the other.
func (r released) on(server acctest.Server) released {
	r.Access = server.HasAuth() && server.HasWorkspaces()
	return r
}

// withNames gives that part its names where the configuration has it, and
// makes what the release cannot: the user of the import block, who is there
// before Terraform. Whatever the test leaves of these is removed when it is
// over, from the default workspace too, where the bare role is.
func (r released) withNames(t *testing.T, s site) released {
	t.Helper()
	if !r.Access {
		return r
	}
	r.FullWorkspace, r.BareWorkspace = s.workspaceName(t), s.workspaceName(t)
	r.User, r.Password = s.userName(t), acctest.RandomName("password")
	r.BareUser, r.BarePassword = s.madeUser(t)
	s.rolesDeletedAfterwards(t, client.DefaultWorkspace, r.Name+"-bare")
	return r
}

// in fills in the lines that depend on the place: the workspace where the
// resources name one, and the artifact location everywhere else, because a
// server with workspaces refuses the attribute.
func (r released) in(named bool, workspace string) released {
	if named {
		r.Workspace = fmt.Sprintf("workspace = %q", workspace)
	} else {
		r.Location = `artifact_location = "s3://tfacc-bucket/released"`
	}
	return r
}

// scoped fills in what depends on the release of the server: whose spending
// the budget policy counts. The one attribute of the release that not every
// tested server takes is the target of a policy, which is for the scopes of
// an endpoint and of a user alone: the oldest tested release has neither
// scope, and the plan refuses both there. So a lane whose release has the
// scope of an endpoint applies a policy for the endpoint of the
// configuration, and a lane whose release has not applies one for the
// workspace, which takes no target. The configuration is held to all the
// release takes over what the lanes of the tested releases apply between
// them (covers), whichever one this lane applies: a lane of the oldest
// release leaves the state of a target to the others. A lane of the newest
// one leaves nothing to another, and the test holds it to that.
func (r released) scoped(forEndpoint bool) released {
	r.Scope = client.BudgetWorkspace
	if forEndpoint {
		r.Scope, r.Target = client.BudgetEndpoint, "target_value   = mlflow_gateway_endpoint.this.id"
	}
	return r
}

// targeted reports whether a lane of a release of MLflow applies the budget
// policy for the endpoint, which has a target: whether the release has that
// scope, by its row of the capability table and by nothing a server says.
// What else the row asks of a server, every place of this test is.
func targeted(mlflow capability.Version) bool {
	row, _ := capability.Lookup(capability.GatewayBudgetEndpointScope)
	return !mlflow.Less(row.Since)
}

func (r released) configuration(t *testing.T) string {
	t.Helper()
	var written strings.Builder
	if err := template.Must(template.New("released").Parse(releasedConfiguration)).Execute(&written, r); err != nil {
		t.Fatal(err)
	}
	return written.String()
}

// releasedPlaces are the places in which a state differs: a server without
// workspaces, where no object names one, and a workspace of the test's own
// on a server with them. The provider is the administrator, who alone can
// manage a webhook, a user and a workspace under the auth app. The second
// place alone has users, roles and workspaces to manage, and is where the
// configuration has them (released.on). One thing of a state depends on the
// database of the server: a data source has the models of an endpoint in the
// order of the server, which is the order they were sent in on SQLite and
// another on PostgreSQL. Both places keep their data in SQLite.
func releasedPlaces() []place {
	return []place{
		{name: "plain", server: acctest.Plain},
		{name: "own-workspace", server: acctest.AuthWS, ownWorkspace: true},
	}
}

// declared is a resource or a data source of a configuration.
type declared struct {
	// kind is "resource" or "data".
	kind, typeName, name string
	// sets are the attributes the block gives a value. What a value has
	// inside, the member of an object or the key of a map, is there with the
	// name of the attribute before it, as in "models.weight".
	sets []string
}

// address is how a state names the block.
func (b declared) address() string {
	if b.kind == "data" {
		return "data." + b.typeName + "." + b.name
	}
	return b.typeName + "." + b.name
}

var (
	// The first line of a block, which may be its only one.
	blockStart = regexp.MustCompile(`^(resource|data) "(mlflow_[a-z_]+)" "([a-z_]+)" \{(\})?$`)
	// An attribute of a block, as the CLI formats a configuration.
	attributeSet = regexp.MustCompile(`^  ([a-z_]+) +=`)
	// What the value of an attribute sets inside: on a line of its own, or
	// after the brace or the comma of an object that is written on one line.
	memberSet = regexp.MustCompile(`(?:^ {4,}|[{,] *)([a-z_]+) +=`)
	// A string, and a comment up to the end of its line. Either may name an
	// attribute and sets none.
	quoted  = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	comment = regexp.MustCompile(` *(?:#|//).*$`)
)

// settingsOf returns a line of a configuration without what its strings say
// and without its comment. The strings go first: an address has two slashes.
func settingsOf(line string) string {
	return comment.ReplaceAllString(quoted.ReplaceAllString(line, `""`), "")
}

// declaredIn reads the blocks of a configuration that is formatted as the CLI
// formats one. Text that it does not take for a block or an attribute is
// missed by the checks that use it, and fails them. So is what lies deeper
// than one object inside an attribute, which is named as if it were a member
// of the attribute itself: no schema has that yet. What a string says and
// what follows a # or two slashes sets nothing; a comment between /* and */
// is not known and is read as configuration.
func declaredIn(configuration string) []declared {
	var (
		blocks []declared
		open   bool
		// within is the attribute whose value the lines are in.
		within string
	)
	for line := range strings.SplitSeq(configuration, "\n") {
		if start := blockStart.FindStringSubmatch(line); start != nil {
			blocks = append(blocks, declared{kind: start[1], typeName: start[2], name: start[3]})
			open, within = start[4] == "", ""
			continue
		}
		line = settingsOf(line)
		if line == "}" {
			open = false
		}
		if !open {
			continue
		}
		last, value := &blocks[len(blocks)-1], line
		if set := attributeSet.FindStringSubmatch(line); set != nil {
			within, value = set[1], line[len(set[0]):]
			last.sets = append(last.sets, within)
		}
		for _, member := range memberSet.FindAllStringSubmatch(value, -1) {
			last.sets = append(last.sets, within+"."+member[1])
		}
	}
	return blocks
}

// settable returns the attributes of a schema that a configuration can set,
// and those of them that it may leave out. A member of an object inside an
// attribute is named with the attributes it is in, as in "models.weight".
func settable(attributes map[string]*tfjson.SchemaAttribute, inside string) (all, optional []string) {
	for _, name := range slices.Sorted(mapKeysOf(attributes)) {
		attribute := attributes[name]
		if !attribute.Required && !attribute.Optional {
			continue
		}
		all = append(all, inside+name)
		if attribute.Optional {
			optional = append(optional, inside+name)
		}
		if nested := attribute.AttributeNestedType; nested != nil {
			members, left := settable(nested.Attributes, inside+name+".")
			all, optional = append(all, members...), append(optional, left...)
		}
	}
	return all, optional
}

// covers says what of a release the configurations leave out: a resource or
// a data source, an attribute that a configuration can set and that no
// block sets, and a resource that is nowhere without the attributes a
// configuration may leave out. An attribute is also the member of an object
// inside one: the weight of a model of an endpoint has a default like any
// other. The configurations are the ones of the places and of the kinds of
// lane, which set different attributes. The schema is the one the installed
// release gave, so this follows the release and not the tree.
//
// What a release has and this does not read is a problem too, and is not
// passed over: a block inside a schema, and every kind of object that is
// neither a resource nor a data source. No release has one yet, and the
// first that does has to be read here before the test follows it.
func covers(schema *tfjson.ProviderSchema, configurations ...string) error {
	configured := map[string][]declared{}
	for _, configuration := range configurations {
		for _, found := range declaredIn(configuration) {
			key := found.kind + " " + found.typeName
			configured[key] = append(configured[key], found)
		}
	}
	var problems []string
	inRelease := map[string]bool{}
	for _, part := range []struct {
		kind    string
		schemas map[string]*tfjson.Schema
	}{{"resource", schema.ResourceSchemas}, {"data", schema.DataSourceSchemas}} {
		for _, name := range slices.Sorted(mapKeysOf(part.schemas)) {
			key := part.kind + " " + name
			inRelease[key] = true
			blocks := configured[key]
			if len(blocks) == 0 {
				problems = append(problems, fmt.Sprintf("there is no `%s %q`, which the release has", part.kind, name))
				continue
			}
			for _, block := range slices.Sorted(mapKeysOf(part.schemas[name].Block.NestedBlocks)) {
				problems = append(problems, fmt.Sprintf("`%s %q` has the block %s, and this test reads the attributes of a "+
					"schema alone", part.kind, name, block))
			}
			all, optional := settable(part.schemas[name].Block.Attributes, "")
			for _, attribute := range all {
				if !slices.ContainsFunc(blocks, func(b declared) bool { return slices.Contains(b.sets, attribute) }) {
					problems = append(problems, fmt.Sprintf("no `%s %q` sets %s, which the release lets a configuration set",
						part.kind, name, attribute))
				}
			}
			leavesAllOut := func(b declared) bool {
				return !slices.ContainsFunc(b.sets, func(set string) bool { return slices.Contains(optional, set) })
			}
			if part.kind == "resource" && len(optional) > 0 && !slices.ContainsFunc(blocks, leavesAllOut) {
				problems = append(problems, fmt.Sprintf("every `resource %q` sets one of %s: one block has to leave out "+
					"all that the release lets a configuration leave out, because a default that changes shows there "+
					"and nowhere else", name, strings.Join(optional, ", ")))
			}
		}
	}
	for _, key := range slices.Sorted(mapKeysOf(configured)) {
		if !inRelease[key] {
			kind, name, _ := strings.Cut(key, " ")
			problems = append(problems, fmt.Sprintf("there is a `%s %q`, which the release does not have", kind, name))
		}
	}
	for _, other := range []struct {
		kind  string
		names []string
	}{
		{"ephemeral resource", slices.Sorted(mapKeysOf(schema.EphemeralResourceSchemas))},
		{"list resource", slices.Sorted(mapKeysOf(schema.ListResourceSchemas))},
		{"action", slices.Sorted(mapKeysOf(schema.ActionSchemas))},
		{"function", slices.Sorted(mapKeysOf(schema.Functions))},
		{"resource identity", slices.Sorted(mapKeysOf(schema.ResourceIdentitySchemas))},
	} {
		for _, name := range other.names {
			problems = append(problems, fmt.Sprintf("the release has the %s %q, and this test reads resources and data "+
				"sources alone", other.kind, name))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("the configuration of this test is not all that release %s takes:\n  %s",
			acctest.LastRelease, strings.Join(problems, "\n  "))
	}
	return nil
}

func TestCovers(t *testing.T) {
	t.Parallel()
	schema := &tfjson.ProviderSchema{
		ResourceSchemas: map[string]*tfjson.Schema{
			"mlflow_thing": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
				"id":          {Computed: true},
				"name":        {Required: true},
				"description": {Optional: true},
				"workspace":   {Optional: true, Computed: true},
				"location":    {Optional: true, Computed: true},
			}}},
			// All a configuration can set is required.
			"mlflow_link": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
				"name": {Required: true}, "id": {Computed: true},
			}}},
			// Objects inside its attributes: a list of them that every
			// configuration has, and one that it may leave out as a whole.
			"mlflow_route": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
				"name": {Required: true},
				"hops": {Required: true, AttributeNestedType: &tfjson.SchemaNestedAttributeType{
					Attributes: map[string]*tfjson.SchemaAttribute{
						"to": {Required: true}, "share": {Optional: true, Computed: true}, "order": {Optional: true},
					},
				}},
				"retry": {Optional: true, AttributeNestedType: &tfjson.SchemaNestedAttributeType{
					Attributes: map[string]*tfjson.SchemaAttribute{"strategy": {Required: true}, "attempts": {Optional: true}},
				}},
			}}},
		},
		DataSourceSchemas: map[string]*tfjson.Schema{
			"mlflow_thing": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
				"id": {Optional: true, Computed: true}, "name": {Optional: true, Computed: true}, "tags": {Computed: true},
			}}},
			"mlflow_server": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{"version": {Computed: true}}}},
		},
	}
	const (
		full = "resource \"mlflow_thing\" \"this\" {\n  name        = \"a\"\n  description = \"b\"\n  %s\n\n" +
			"  tags = {\n    name = \"not an attribute of the block\"\n  }\n}\n\n"
		bare = "resource \"mlflow_thing\" \"bare\" {\n  name = \"c\"\n}\n\n"
		link = "resource \"mlflow_link\" \"this\" {\n  name = mlflow_thing.this.name\n}\n\n"
		// One object on a line and one over several, as the CLI leaves both.
		route = "resource \"mlflow_route\" \"this\" {\n  name = \"e\"\n\n  hops = [\n" +
			"    { to = mlflow_thing.this.id, share = 0.7 },\n" +
			"    {\n      to    = mlflow_thing.bare.id\n      order = 1\n    },\n  ]\n\n" +
			"  retry = { strategy = \"again\", attempts = 2 }\n}\n\n"
		bareRoute = "resource \"mlflow_route\" \"bare\" {\n  name = \"f\"\n  hops = [{ to = mlflow_thing.this.id }]\n}\n\n"
		byName    = "data \"mlflow_thing\" \"this\" {\n  name = mlflow_thing.this.name\n}\n\n"
		byID      = "data \"mlflow_thing\" \"by_id\" {\n  id = mlflow_thing.this.id\n}\n\n"
		server    = "data \"mlflow_server\" \"this\" {}\n"
		named     = `workspace = "w"`
		located   = `location = "s3://bucket"`
		notThere  = "resource \"mlflow_other\" \"this\" {\n  name = \"d\"\n}\n\n"
	)
	inWorkspace, elsewhere := fmt.Sprintf(full, named), fmt.Sprintf(full, located)
	routes := route + bareRoute
	rest := bare + link + routes + byName + byID + server
	// A release with what the test does not read: a block inside a schema,
	// and the kinds of object that are neither a resource nor a data source.
	unread := &tfjson.ProviderSchema{
		ResourceSchemas: map[string]*tfjson.Schema{"mlflow_link": {Block: &tfjson.SchemaBlock{
			Attributes:   map[string]*tfjson.SchemaAttribute{"name": {Required: true}},
			NestedBlocks: map[string]*tfjson.SchemaBlockType{"timeouts": {}},
		}}},
		EphemeralResourceSchemas: map[string]*tfjson.Schema{"mlflow_token": {}},
		ListResourceSchemas:      map[string]*tfjson.Schema{"mlflow_link": {}},
		ActionSchemas:            map[string]*tfjson.ActionSchema{"mlflow_test": {}},
		Functions:                map[string]*tfjson.FunctionSignature{"parse_id": {}},
		ResourceIdentitySchemas:  map[string]*tfjson.IdentitySchema{"mlflow_link": {}},
	}
	tests := []struct {
		name string
		// schema is the release; nil for the one above.
		schema         *tfjson.ProviderSchema
		configurations []string
		want           []string // empty: no error
	}{
		{name: "the places set everything between them", configurations: []string{inWorkspace + rest, elsewhere + rest}},
		{
			name:           "one place alone",
			configurations: []string{inWorkspace + rest},
			want:           []string{"no `resource \"mlflow_thing\"` sets location, which the release lets a configuration set"},
		},
		{
			name: "no block without the attributes that may be left out",
			configurations: []string{
				inWorkspace + link + routes + byName + byID + server, elsewhere + link + routes + byName + byID + server,
			},
			want: []string{"every `resource \"mlflow_thing\"` sets one of description, location, workspace: one block has to " +
				"leave out all"},
		},
		{
			// The block of the one place that leaves the line of the place
			// out is the bare one of a resource with nothing else to leave out.
			name: "a block that is bare in one of the places",
			configurations: []string{
				"resource \"mlflow_thing\" \"this\" {\n  name = \"a\"\n  " + named + "\n  " + located + "\n  description = \"b\"\n}\n" +
					link + routes + byName + byID + server,
				"resource \"mlflow_thing\" \"this\" {\n  name = \"a\"\n  \n}\n" + link + routes + byName + byID + server,
			},
		},
		{
			name:           "a member of an object that no block sets",
			configurations: []string{inWorkspace + strings.Replace(rest, ", share = 0.7", "", 1), elsewhere},
			want:           []string{"no `resource \"mlflow_route\"` sets hops.share, which the release lets a configuration set"},
		},
		{
			// The default of a member shows in an object that leaves it out,
			// as the default of an attribute does in a block.
			name: "no block without the members that may be left out",
			configurations: []string{
				inWorkspace + strings.Replace(rest, "[{ to = mlflow_thing.this.id }]", "[{ to = mlflow_thing.this.id, share = 1 }]", 1),
				elsewhere,
			},
			want: []string{"every `resource \"mlflow_route\"` sets one of hops.order, hops.share, retry, retry.attempts: one " +
				"block has to leave out all"},
		},
		{
			// The share is named by a comment and by a string, and set by
			// neither. The two slashes of an address begin no comment: what
			// follows them on the line still counts.
			name: "a member that only a comment and a string name",
			configurations: []string{
				inWorkspace + strings.NewReplacer(
					"{ to = mlflow_thing.this.id, share = 0.7 },", "{ to = \"the id, share = 0.7\" }, # a comment, share = 0.7",
					"strategy = \"again\"", "strategy = \"http://again\"",
					"      order = 1\n", "      order = 1 // and no, share = 0.7\n",
				).Replace(rest),
				elsewhere,
			},
			want: []string{"no `resource \"mlflow_route\"` sets hops.share, which the release lets a configuration set"},
		},
		{
			name:           "an object that may be left out is in no block",
			configurations: []string{inWorkspace + strings.Replace(rest, "  retry = { strategy = \"again\", attempts = 2 }\n", "", 1), elsewhere},
			want: []string{
				"no `resource \"mlflow_route\"` sets retry, which the release lets a configuration set",
				"no `resource \"mlflow_route\"` sets retry.attempts, which the release lets a configuration set",
				"no `resource \"mlflow_route\"` sets retry.strategy, which the release lets a configuration set",
			},
		},
		{
			name:           "a data source is read in one way only, and one is not there",
			configurations: []string{inWorkspace + bare + link + routes + byName, elsewhere},
			want: []string{
				"no `data \"mlflow_thing\"` sets id, which the release lets a configuration set",
				"there is no `data \"mlflow_server\"`, which the release has",
			},
		},
		{
			name:           "a resource of the release is not there, and one is there that the release does not have",
			configurations: []string{inWorkspace + elsewhere + bare + routes + byName + byID + server + notThere},
			want: []string{
				"there is no `resource \"mlflow_link\"`, which the release has",
				"there is a `resource \"mlflow_other\"`, which the release does not have",
			},
		},
		{
			name: "a release with what the test does not read", schema: unread, configurations: []string{link},
			want: []string{
				"`resource \"mlflow_link\"` has the block timeouts, and this test reads the attributes of a schema alone",
				"the release has the ephemeral resource \"mlflow_token\", and this test reads resources and data sources alone",
				"the release has the list resource \"mlflow_link\"", "the release has the action \"mlflow_test\"",
				"the release has the function \"parse_id\"", "the release has the resource identity \"mlflow_link\"",
			},
		},
		{
			name: "nothing",
			want: []string{
				"there is no `resource \"mlflow_link\"`", "there is no `resource \"mlflow_route\"`",
				"there is no `resource \"mlflow_thing\"`",
				"there is no `data \"mlflow_server\"`", "there is no `data \"mlflow_thing\"`",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			release := schema
			if tc.schema != nil {
				release = tc.schema
			}
			err := covers(release, tc.configurations...)
			if len(tc.want) == 0 {
				if err != nil {
					t.Errorf("covers() = %v, want nil", err)
				}
				return
			}
			for _, want := range tc.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("covers() = %v, want it to say %q", err, want)
				}
			}
			if err != nil && strings.Count(err.Error(), "\n") != len(tc.want) {
				t.Errorf("covers() = %v, want %d problems", err, len(tc.want))
			}
		})
	}
}

// stateEntry is what a state says of one resource or data source.
type stateEntry struct {
	// provider is the address of the provider the state names for it.
	provider string
	// version is the version of the schema its values were written with.
	version uint64
	values  map[string]any
}

// stateValues are the entries of a state by their addresses.
type stateValues map[string]stateEntry

// remembered keeps the state as a step left it, and fails for a state that
// another provider than the one of the address wrote.
func (values *stateValues) remembered(provider string) statecheck.StateCheck {
	return keepState{into: values, provider: provider}
}

type keepState struct {
	into     *stateValues
	provider string
}

func (c keepState) CheckState(_ context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	read, err := valuesOf(req.State)
	if err != nil {
		resp.Error = err
		return
	}
	for _, address := range slices.Sorted(mapKeysOf(read)) {
		if read[address].provider != c.provider {
			resp.Error = fmt.Errorf("the state names the provider %s for %s, want the last release, %s",
				read[address].provider, address, c.provider)
			return
		}
	}
	*c.into = read
}

func valuesOf(state *tfjson.State) (stateValues, error) {
	if state == nil || state.Values == nil || state.Values.RootModule == nil {
		return nil, fmt.Errorf("the state is empty")
	}
	read := stateValues{}
	for _, entry := range state.Values.RootModule.Resources {
		read[entry.Address] = stateEntry{provider: entry.ProviderName, version: entry.SchemaVersion, values: entry.AttributeValues}
	}
	return read, nil
}

// upgrade is one thing that a state upgrader of the working tree does on
// purpose to a state of the last release: what the comparison of the two
// states would otherwise report as lost or changed.
type upgrade struct {
	// resource is the type of the resource, such as "mlflow_webhook", and
	// attribute the name the last release wrote.
	resource, attribute string
	// to is the name the value has now. It is the name it had when only
	// its form changed, and empty when the attribute is gone for good.
	to string
	// as turns the value the release wrote into the one the upgrader
	// writes; nil when the value stays what it was.
	as func(was any) any
	// version is the version of the schema whose upgrader does it.
	version uint64
}

// upgraded are the upgrades between the last release and the working tree.
// It is empty as long as no schema has a newer version than the last
// release wrote. A change that adds a state upgrader adds its entry here,
// and the first pull request after the release that carries the upgrader
// takes the entry out again: lostOrChanged fails for an entry whose version
// the state of the last release already has.
var upgraded []upgrade

// unchanged is a state check: everything the remembered state says, the
// state still says, but for what a state upgrader changed on purpose. An
// attribute that the remembered state does not have is none of its
// business: a newer provider may add one.
func (values *stateValues) unchanged(upgrades []upgrade) statecheck.StateCheck {
	return sameState{as: values, upgrades: upgrades}
}

type sameState struct {
	as       *stateValues
	upgrades []upgrade
}

func (c sameState) CheckState(_ context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	now, err := valuesOf(req.State)
	if err != nil {
		resp.Error = err
		return
	}
	resp.Error = lostOrChanged(*c.as, now, c.upgrades)
}

// typeOf returns the type of the resource or data source at an address.
func typeOf(address string) string {
	return address[:strings.LastIndex(address, ".")]
}

// lostOrChanged names every value of before that now does not have as it
// was, and every upgrade that is not what the two states show.
func lostOrChanged(before, now stateValues, upgrades []upgrade) error {
	if len(before) == 0 {
		return fmt.Errorf("no state was remembered to compare this one with")
	}
	var problems []string
	applied := make([]bool, len(upgrades))
	for _, address := range slices.Sorted(mapKeysOf(before)) {
		was := before[address]
		is, found := now[address]
		if !found {
			problems = append(problems, address+" is gone from the state")
			continue
		}
		if is.provider != was.provider {
			problems = append(problems, fmt.Sprintf("%s is under the provider %s; the last release wrote it under %s",
				address, is.provider, was.provider))
		}
		for _, attribute := range slices.Sorted(mapKeysOf(was.values)) {
			name, want := attribute, was.values[attribute]
			at := slices.IndexFunc(upgrades, func(u upgrade) bool {
				return u.resource == typeOf(address) && u.attribute == attribute
			})
			if at >= 0 {
				applied[at] = true
				change := upgrades[at]
				_, still := is.values[attribute]
				switch {
				case was.version >= change.version:
					problems = append(problems, fmt.Sprintf("%s.%s has an entry in `upgraded` for the schema version %d, and "+
						"the last release wrote the version %d: take the entry out", address, attribute, change.version, was.version))
					continue
				case is.version < change.version:
					problems = append(problems, fmt.Sprintf("%s.%s has an entry in `upgraded` for the schema version %d, and "+
						"the state has the version %d: no upgrader ran", address, attribute, change.version, is.version))
					continue
				case still && change.to != attribute:
					problems = append(problems, fmt.Sprintf("%s.%s is still in the state, and its entry in `upgraded` says "+
						"that the schema version %d takes it away", address, attribute, change.version))
					continue
				case change.to == "":
					continue
				}
				name = change.to
				if change.as != nil {
					want = change.as(want)
				}
			}
			got, kept := is.values[name]
			if !kept {
				problems = append(problems, fmt.Sprintf("%s.%s is gone from the state; it was %v", address, name, want))
			} else if !reflect.DeepEqual(want, got) {
				problems = append(problems, fmt.Sprintf("%s.%s is %v (%T); the last release wrote %v (%T)",
					address, name, got, got, want, want))
			}
		}
	}
	for at, change := range upgrades {
		if !applied[at] {
			problems = append(problems, fmt.Sprintf("`upgraded` has an entry for %s.%s, which the last release did not "+
				"write: take the entry out", change.resource, change.attribute))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("the state is not what the last release wrote:\n  %s", strings.Join(problems, "\n  "))
	}
	return nil
}

func mapKeysOf[V any](values map[string]V) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for key := range values {
			if !yield(key) {
				return
			}
		}
	}
}

func TestLostOrChanged(t *testing.T) {
	t.Parallel()
	const released, other = "registry.terraform.io/jamalshahverdiev/mlflow", "registry.terraform.io/hashicorp/mlflow"
	entry := func(values map[string]any) stateEntry { return stateEntry{provider: released, values: values} }
	upgradedTo := func(version uint64, values map[string]any) stateEntry {
		return stateEntry{provider: released, version: version, values: values}
	}
	before := stateValues{
		"mlflow_experiment.this":   entry(map[string]any{"id": "7", "name": "one", "tags": map[string]any{"team": "a"}}),
		"data.mlflow_server.this":  entry(map[string]any{"version": "3.18.1"}),
		"mlflow_webhook.this":      entry(map[string]any{"secret_wo_version": 3, "description": nil}),
		"mlflow_registered_model.": entry(map[string]any{"name": "m"}),
	}
	same := func(change func(now stateValues)) stateValues {
		now := stateValues{
			"mlflow_experiment.this":   entry(map[string]any{"id": "7", "name": "one", "tags": map[string]any{"team": "a"}}),
			"data.mlflow_server.this":  entry(map[string]any{"version": "3.18.1"}),
			"mlflow_webhook.this":      entry(map[string]any{"secret_wo_version": 3, "description": nil}),
			"mlflow_registered_model.": entry(map[string]any{"name": "m"}),
		}
		change(now)
		return now
	}
	// What the upgraders of a made-up next schema of the experiment do: the
	// id becomes a number, the name moves and the tags go.
	asNumber := func(was any) any { return len(was.(string)) + 6 }
	upgrades := []upgrade{
		{resource: "mlflow_experiment", attribute: "id", to: "id", as: asNumber, version: 1},
		{resource: "mlflow_experiment", attribute: "name", to: "title", version: 1},
		{resource: "mlflow_experiment", attribute: "tags", version: 1},
	}
	upgradedExperiment := func(now stateValues) {
		now["mlflow_experiment.this"] = upgradedTo(1, map[string]any{"id": 7, "title": "one"})
	}
	tests := []struct {
		name     string
		now      stateValues
		upgrades []upgrade
		wantErr  []string // empty: no error
	}{
		{
			name: "the same, and an attribute and a resource that are new",
			now: same(func(now stateValues) {
				now["mlflow_experiment.this"].values["new"] = true
				now["mlflow_new.this"] = entry(map[string]any{"id": "1"})
			}),
		},
		{
			name: "a value, a type, a null and a resource changed",
			now: stateValues{
				"mlflow_experiment.this":  entry(map[string]any{"id": 7, "name": "one", "tags": map[string]any{"team": "b"}}),
				"data.mlflow_server.this": entry(map[string]any{}),
				"mlflow_webhook.this":     entry(map[string]any{"secret_wo_version": 3, "description": ""}),
			},
			wantErr: []string{
				"data.mlflow_server.this.version is gone from the state; it was 3.18.1",
				"mlflow_experiment.this.id is 7 (int); the last release wrote 7 (string)",
				"mlflow_experiment.this.tags is map[team:b]",
				"mlflow_registered_model. is gone from the state",
				"mlflow_webhook.this.description is  (string); the last release wrote <nil> (<nil>)",
			},
		},
		{
			// The state is read under another address than the release wrote
			// it under: a user's state is not.
			name: "another provider",
			now: same(func(now stateValues) {
				now["mlflow_webhook.this"] = stateEntry{provider: other, values: now["mlflow_webhook.this"].values}
			}),
			wantErr: []string{"mlflow_webhook.this is under the provider " + other + "; the last release wrote it under " + released},
		},
		{name: "what the upgraders did on purpose", now: same(upgradedExperiment), upgrades: upgrades},
		{
			name: "an upgrader did something else than its entry says",
			now: same(func(now stateValues) {
				now["mlflow_experiment.this"] = upgradedTo(1, map[string]any{"id": "7", "name": "one", "title": "two", "tags": nil})
			}),
			upgrades: upgrades,
			wantErr: []string{
				"mlflow_experiment.this.id is 7 (string); the last release wrote 7 (int)",
				"mlflow_experiment.this.name is still in the state, and its entry in `upgraded` says that the schema version 1 takes it away",
				"mlflow_experiment.this.tags is still in the state, and its entry in `upgraded` says that the schema version 1 takes it away",
			},
		},
		{
			name: "a value that an upgrader moved is not there",
			now: same(func(now stateValues) {
				now["mlflow_experiment.this"] = upgradedTo(1, map[string]any{"id": 7})
			}),
			upgrades: upgrades,
			wantErr:  []string{"mlflow_experiment.this.title is gone from the state; it was one"},
		},
		{
			name:     "no upgrader ran",
			now:      same(func(stateValues) {}),
			upgrades: upgrades[:1],
			wantErr: []string{"mlflow_experiment.this.id has an entry in `upgraded` for the schema version 1, and the state " +
				"has the version 0: no upgrader ran"},
		},
		{
			name:     "an entry for what the last release did not write",
			now:      same(func(stateValues) {}),
			upgrades: []upgrade{{resource: "mlflow_experiment", attribute: "title", to: "name", version: 1}},
			wantErr:  []string{"`upgraded` has an entry for mlflow_experiment.title, which the last release did not write: take the entry out"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := lostOrChanged(before, tc.now, tc.upgrades)
			if len(tc.wantErr) == 0 {
				if err != nil {
					t.Errorf("lostOrChanged() = %v, want nil", err)
				}
				return
			}
			for _, want := range tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("lostOrChanged() = %v, want it to say %q", err, want)
				}
			}
			if err != nil && strings.Count(err.Error(), "\n") != len(tc.wantErr) {
				t.Errorf("lostOrChanged() = %v, want %d problems", err, len(tc.wantErr))
			}
		})
	}
	if err := lostOrChanged(nil, before, nil); err == nil {
		t.Error("lostOrChanged() with nothing remembered = nil, want an error: it would compare with nothing")
	}
	// The pin has moved to the release that carries the upgrader: its state
	// has the new version, and the entry is for nothing any more.
	moved := stateValues{"mlflow_experiment.this": upgradedTo(1, map[string]any{"id": 7, "title": "one"})}
	err := lostOrChanged(moved, moved, upgrades[:1])
	if want := "mlflow_experiment.this.id has an entry in `upgraded` for the schema version 1, and the last release wrote " +
		"the version 1: take the entry out"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("lostOrChanged() with an entry that the last release has caught up with = %v, want it to say %q", err, want)
	}
}

// TestAccReleasedState: a state that the last release of the provider wrote
// is one that the provider of the working tree changes nothing in. Every
// user has such a state on the day of the next release, and a schema that
// reads it differently fails their first plan, or changes their objects.
//
// The first step applies releasedConfiguration with the release, installed
// from the registry of the CLI. The second runs the same configuration with
// the provider of the working tree: the plan is empty before the apply and
// after it, the state names the same provider and keeps every value the
// release wrote, and the provider sends nothing to the server but reads.
// Which of the two providers sent a request is read off the request itself.
// At the end the provider of the working tree destroys what the release
// created, and the one user that the release imported. No server is left
// with an experiment that it made for an endpoint on its own, at any of these
// moments.
//
// The server without the basic-auth app has no users, roles and workspaces
// to manage, so the configuration of that place is without them, and the
// place on the server with workspaces is where their states are written and
// read.
//
// It runs alone, not beside the other tests: acctest.Released says why.
func TestAccReleasedState(t *testing.T) {
	if !acctest.Enabled() {
		t.Skip("acceptance tests run with TF_ACC=1 against the test servers; use make testacc")
	}
	lane := acctest.DeclaredLane(t)
	places := slices.DeleteFunc(releasedPlaces(), func(where place) bool {
		return !slices.Contains(lane.Servers, where.server)
	})
	if len(places) == 0 {
		t.Skipf("this lane has none of the servers this test runs against (it has %v)", lane.Servers)
	}
	// One download for all the places.
	release := acctest.Released(t)
	// What the places and the lanes of the tested releases of MLflow apply
	// between them is all the release takes, whichever of them this lane is
	// and has. A kind of lane that no tested release makes is applied by
	// nobody, and counts for nothing here.
	var kinds []bool
	for _, mlflow := range capability.Tested() {
		if kind := targeted(mlflow); !slices.Contains(kinds, kind) {
			kinds = append(kinds, kind)
		}
	}
	everywhere := make([]string, 0, len(releasedPlaces())*len(kinds))
	for _, where := range releasedPlaces() {
		for _, forEndpoint := range kinds {
			everywhere = append(everywhere,
				released{}.on(where.server).in(where.ownWorkspace, where.name).scoped(forEndpoint).configuration(t))
		}
	}
	if err := covers(release.Schema, everywhere...); err != nil {
		t.Fatal(err)
	}
	// Decided from the release the lane declares, as every test decides what
	// a server can do.
	forEndpoint := targeted(lane.Version)
	applied := make([]string, 0, len(places))

	for _, where := range places {
		t.Run(where.name, func(t *testing.T) {
			s, sent := where.open(t, acctest.Use(t, where.server)).through(t)
			inbox := acctest.NewInbox(t)
			values := released{
				Name: acctest.RandomName("released"), Versioned: acctest.RandomName("released-versions"),
				URL: inbox.URL, Secret: acctest.RandomName("secret"),
				Key: acctest.RandomName("key"), BareKey: acctest.RandomName("key"),
			}.on(where.server).in(s.named, s.workspace).scoped(forEndpoint).withNames(t, s)
			s.modelWithVersions(t, values.Versioned, 2)
			s.createSecret(t, s.server(), client.GatewaySecretSettings{Name: values.Name + "-without-value"}, map[string]string{})
			configuration, bare := s.provider+values.configuration(t), values.Name+"-bare"
			applied = append(applied, configuration)
			// With usage tracking and no experiment of its own, a server makes
			// one where the endpoint is. The bare endpoint names no workspace.
			inDefault := s
			inDefault.workspace = client.DefaultWorkspace
			noExperiment := all(s.noExperimentOfTheServer(t, values.Name), inDefault.noExperimentOfTheServer(t, bare))

			tags := map[string]string{"team": "a", "empty": "", "mlflow.note.content": "Written by the last release."}
			holds := slices.Concat(values.gateway(s), values.access(t, s), []statecheck.StateCheck{
				s.serverHolds(experimentAddress, held{name: values.Name, tags: tags, location: locationOf(values.Location)}),
				s.modelIs(modelAddress, heldModel{
					name: values.Name, description: "Written by the last release.",
					tags: map[string]string{"stage": "test", "empty": ""},
				}),
				s.aliasIs(aliasAddress, heldAlias{name: values.Versioned, alias: "champion", version: 2}),
				s.webhookIs(webhookAddress, heldWebhook{
					name: values.Name, url: inbox.URL, description: "Written by the last release.", status: "DISABLED",
					events: []string{quietEvent, "PROMPT_ALIAS DELETED"}, secretVersion: 3,
				}),
				// What names no workspace is in the one the provider works in,
				// which is the default one of the server.
				s.serverHolds("mlflow_experiment.bare", held{name: bare, workspace: client.DefaultWorkspace}),
				s.modelIs("mlflow_registered_model.bare", heldModel{name: bare, workspace: client.DefaultWorkspace}),
				s.webhookIs("mlflow_webhook.bare", heldWebhook{
					name: bare, url: inbox.URL, events: []string{quietEvent}, workspace: client.DefaultWorkspace,
				}),
			})
			var asReleased stateValues
			nothing := []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}
			works := all(s.signsWith(t, inbox, values.Name, values.Secret), values.logsIn(t, s), noExperiment)

			resource.Test(t, resource.TestCase{
				CheckDestroy: all(
					s.checkDestroyed, s.modelsDestroyed, s.webhooksDestroyed, s.gatewayDestroyed, noExperiment, values.accessGone(s),
					func(*terraform.State) error { return removedByTheTree(configuration, sent()) },
				),
				Steps: []resource.TestStep{
					{
						ExternalProviders: release.Providers,
						Config:            configuration,
						ConfigStateChecks: append(slices.Clone(holds),
							asReleased.remembered(release.Address), hasEveryBlock(configuration)),
						Check: all(works, func(*terraform.State) error { return sentByTheRelease(sent()) }),
					},
					{
						ProtoV6ProviderFactories: acctest.ProviderFactories(),
						Config:                   configuration,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: nothing, PostApplyPreRefresh: nothing, PostApplyPostRefresh: nothing,
						},
						ConfigStateChecks: append(slices.Clone(holds), asReleased.unchanged(upgraded)),
						Check:             all(works, func(*terraform.State) error { return readByTheTree(sent()) }),
					},
				},
			})
		})
	}
	// The newest tested release of MLflow takes all that the provider lets a
	// configuration set, so its lane leaves nothing to another: what it
	// applied in the places is held to the release on its own. Without this,
	// a lane that applies the wrong kind of configuration would take an
	// attribute out of every state without a word, because the kind it should
	// have applied was counted above all the same; and so would a place that
	// applies the configuration of another one, without the part that only
	// its server can have.
	if len(applied) == len(releasedPlaces()) && !lane.Version.Less(capability.Newest()) {
		if err := covers(release.Schema, applied...); err != nil {
			t.Errorf("this lane has MLflow %s, which is no older than the newest tested release, and every place of "+
				"the test, so it has to apply all of the release on its own: %v", lane.Version, err)
		}
	}
}

// gateway returns what a state and the server have to say of the objects of
// the AI Gateway that releasedConfiguration has, filled in with r.
func (r released) gateway(s site) []statecheck.StateCheck {
	const (
		bareSecret, bareDefinition = "mlflow_gateway_secret.bare", "mlflow_gateway_model_definition.bare"
		bareEndpoint, bareBudget   = "mlflow_gateway_endpoint.bare", "mlflow_gateway_budget_policy.bare"
		bareEndpointRead           = "data.mlflow_gateway_endpoint.bare"
	)
	bare := r.Name + "-bare"
	policy := heldBudget{amount: "1250.75", unit: "WEEKS", value: 2, scope: r.Scope, action: client.BudgetReject}
	if r.Target != "" {
		policy.targetOf = endpointAddress
	}
	return []statecheck.StateCheck{
		s.secretIs(secretAddress, heldSecret{
			name: r.Name, provider: "openai", value: map[string]string{"api_key": r.Key},
			authConfig: map[string]string{"auth_mode": "api_key", "empty": ""}, version: 3,
		}),
		s.definitionIs(definitionAddress, heldDefinition{name: r.Name, provider: "openai", model: "gpt-4o-mini", secretOf: secretAddress}),
		s.endpointIs(endpointAddress, heldEndpoint{
			name:    r.Name,
			models:  []routed{{of: "this", linkage: primary, weight: "0.7"}, {of: "this", linkage: fallback, order: "1"}},
			routing: trafficSplit, strategy: sequential, attempts: 2, tracking: true, experimentOf: experimentAddress,
			tags: map[string]string{"team": "a", "empty": ""},
		}),
		s.budgetIs(budgetAddress, policy),
		// What names no workspace is in the default one of the server.
		s.secretIs(bareSecret, heldSecret{
			name: bare, value: map[string]string{"api_key": r.BareKey}, version: 1, workspace: client.DefaultWorkspace,
		}),
		s.definitionIs(bareDefinition, heldDefinition{
			name: bare, provider: "openai", model: "gpt-4o", secretOf: bareSecret, workspace: client.DefaultWorkspace,
		}),
		// Without usage tracking, and its one model with the weight that is
		// the default.
		s.endpointIs(bareEndpoint, heldEndpoint{
			name: bare, models: []routed{{of: "bare", linkage: primary}}, workspace: client.DefaultWorkspace,
		}),
		s.budgetIs(bareBudget, heldBudget{
			amount: "100", unit: "DAYS", value: 1, scope: client.BudgetGlobal, action: client.BudgetAlert,
			workspace: client.DefaultWorkspace,
		}),
		// The keys of the secret that has no value are a set without a
		// member, which is not null.
		statecheck.ExpectKnownValue("data.mlflow_gateway_secret.without_value", tfjsonpath.New("secret_value_keys"),
			knownvalue.SetExact([]knownvalue.Check{})),
		// What the bare endpoint does not have is null where a data source
		// reads it, and its tags are a map without a member. Were one of them
		// something else one day, the state of the release would no longer
		// have the form that this data source is here for.
		statecheck.ExpectKnownValue(bareEndpointRead, tfjsonpath.New("routing_strategy"), knownvalue.Null()),
		statecheck.ExpectKnownValue(bareEndpointRead, tfjsonpath.New("experiment_id"), knownvalue.Null()),
		statecheck.ExpectKnownValue(bareEndpointRead, tfjsonpath.New("fallback"), knownvalue.Null()),
		statecheck.ExpectKnownValue(bareEndpointRead, tfjsonpath.New("tags"), knownvalue.MapExact(map[string]knownvalue.Check{})),
	}
}

// access returns what a state and the server have to say of the workspaces,
// the users, the roles and what the users hold, where the configuration has
// them: each as the configuration asks for it, through the second client,
// and the state as the server has it.
func (r released) access(t *testing.T, s site) []statecheck.StateCheck {
	t.Helper()
	if !r.Access {
		return nil
	}
	const (
		bareWorkspace, bareUser, bareRole = "mlflow_workspace.bare", "mlflow_user.bare", "mlflow_role.bare"
		written                           = "Written by the last release."
		model                             = "registered_model"
	)
	bare := r.Name + "-bare"
	full := heldWorkspace{
		name: r.FullWorkspace, description: written, root: "s3://tfacc-artifacts/" + r.FullWorkspace,
		mode: string(client.WorkspaceCascade),
	}
	// The role that sets everything is in the workspace of the configuration,
	// and what names no workspace is in the default one of the server.
	inFull, inDefault := s, s
	inFull.workspace, inDefault.workspace = r.FullWorkspace, client.DefaultWorkspace
	return []statecheck.StateCheck{
		s.workspaceIs(workspaceAddress, full),
		s.workspaceIs(bareWorkspace, heldWorkspace{name: r.BareWorkspace}),
		s.userIs(userAddress, heldUser{name: r.User, admin: true, passwordVersion: 3}),
		// As an import leaves a user: no administrator, and no version of a
		// password.
		s.userIs(bareUser, heldUser{name: r.BareUser}),
		inFull.roleIs(roleAddress, heldRole{name: r.Name, description: written}),
		inDefault.roleIs(bareRole, heldRole{name: bare}),
		inFull.permissionIs(rolePermissionAddress, heldPermission{resourceType: model, pattern: "*", permission: "EDIT"}),
		inFull.permissionIs("mlflow_role_permission.member", heldPermission{resourceType: "workspace", pattern: "*", permission: "USE"}),
		inFull.assignmentIs(roleAssignmentAddress, r.User),
		s.grantIs(heldGrant{username: r.User, resourceType: model, pattern: r.Name, permission: "READ"}),
		grantIs{site: inDefault, address: "mlflow_user_permission.bare", want: heldGrant{
			username: r.BareUser, resourceType: model, pattern: bare, permission: "EDIT",
		}},
		// The permissions in the order the data source promises, which is not
		// one that the CLI or the server decides.
		inFull.roleDataIs("data.mlflow_role.this", lookedUpRole{
			name: r.Name, description: written, permissions: []string{"EDIT on registered_model *", "USE on workspace *"},
		}),
		// Null for the description and a list without a member, as roleDataIs
		// reads both, and null for all that the bare workspace does not have.
		inDefault.roleDataIs("data.mlflow_role.bare", lookedUpRole{name: bare, permissions: []string{}}),
		// The user of the configuration, and not whoever the state names: the
		// administrator of the server is one too.
		statecheck.ExpectKnownValue("data.mlflow_user.this", tfjsonpath.New("username"), knownvalue.StringExact(r.User)),
		s.userDataIs("data.mlflow_user.this", true),
		s.workspaceDataIs("data.mlflow_workspace.this", full),
		s.workspaceDataIs("data.mlflow_workspace.bare", heldWorkspace{name: r.BareWorkspace}),
		// The administrator is listed every workspace of the server: the two
		// of the configuration, which the list has only because it waits for
		// them, the one of the place and the default one, and whatever a run
		// that was cut short left behind.
		s.workspacesListed(t, "data.mlflow_workspaces.this", false,
			r.FullWorkspace, r.BareWorkspace, s.workspace, client.DefaultWorkspace),
	}
}

// logsIn is the check of a step that the two users log in, where the
// configuration has them: the one with the password of the configuration,
// as an administrator, and the one that was imported with the password it
// was created with, which no request of a provider named.
func (r released) logsIn(t *testing.T, s site) func(*terraform.State) error {
	t.Helper()
	if !r.Access {
		return all()
	}
	return all(s.logsIn(t, r.User, r.Password, true), s.logsIn(t, r.BareUser, r.BarePassword, false))
}

// accessGone is the check after the destroy that the server has none of the
// users and of the workspaces any more, and not the role that was in the
// default workspace. With a user the server deletes what the user held, with
// a role its permissions and its holders, and with a workspace its roles, so
// none of those is left then; that the provider took each of them away
// itself is what removedByTheTree looks for.
func (r released) accessGone(s site) func(*terraform.State) error {
	if !r.Access {
		return all()
	}
	bare := r.Name + "-bare"
	return all(
		s.usersGone(&r.User, &r.BareUser),
		s.rolesGoneFrom(client.DefaultWorkspace, &bare),
		s.workspacesGone(&r.FullWorkspace, &r.BareWorkspace),
	)
}

// removedWith are the kinds of object that the server removes with another
// object of the configuration, each with the route of the request that
// removes one: a permission goes with its role or its user, an assignment
// with either, and a role with its workspace.
var removedWith = map[string]string{
	rolePermissionType: "/api/3.0/mlflow/roles/permissions/remove",
	roleAssignmentType: "/api/3.0/mlflow/roles/unassign",
	userPermissionType: "/api/3.0/mlflow/users/permissions/revoke",
	roleType:           "/api/3.0/mlflow/roles/delete",
}

// removedByTheTree fails unless the provider of the working tree sent a
// request that removes it for every object of a configuration that the
// server removes with another one. After the destroy the server has none of
// those whatever the provider did, and a provider that reads the state of
// the last release in another way may send nothing for one: it holds a
// permission, an assignment and a role to what the state says of them before
// it removes one. A request that was repeated counts once more, which is no
// fault.
//
// Where the provider of the working tree sent nothing at all, its step was
// not reached: the test has failed in the step of the release, which is then
// the provider that destroys, and this has nothing to add to that failure.
func removedByTheTree(configuration string, requests []acctest.Request) error {
	want, got := map[string]int{}, map[string]int{}
	for _, block := range declaredIn(configuration) {
		if route, found := removedWith[block.typeName]; found && block.kind == "resource" {
			want[route]++
		}
	}
	ofTheTree := 0
	for _, request := range requests {
		if request.Agent == releaseAgent {
			continue
		}
		ofTheTree++
		for route := range want {
			if request.Method != http.MethodGet && strings.HasSuffix(request.Path, route) {
				got[route]++
			}
		}
	}
	if ofTheTree == 0 {
		return nil
	}
	var problems []string
	for _, route := range slices.Sorted(mapKeysOf(want)) {
		if got[route] < want[route] {
			problems = append(problems, fmt.Sprintf("requests to %s: %d, and objects of the configuration that such a "+
				"request removes: %d", route, got[route], want[route]))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("the provider of the working tree did not remove everything itself that the server removes "+
			"with something else:\n  %s", strings.Join(problems, "\n  "))
	}
	return nil
}

// locationOf reads the artifact location out of its line of the
// configuration; empty when the configuration leaves it to the server.
func locationOf(line string) string {
	_, value, _ := strings.Cut(line, "= ")
	return strings.Trim(value, `"`)
}

// hasEveryBlock is a state check: the state has an entry for every resource
// and data source of the configuration and for nothing else, so that none
// of them is compared with nothing in the next step.
func hasEveryBlock(configuration string) statecheck.StateCheck {
	return everyBlock{configuration: configuration}
}

type everyBlock struct {
	configuration string
}

func (c everyBlock) CheckState(_ context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	values, err := valuesOf(req.State)
	if err != nil {
		resp.Error = err
		return
	}
	resp.Error = blocksIn(c.configuration, values)
}

// blocksIn fails unless the entries of a state are the blocks of a
// configuration.
func blocksIn(configuration string, values stateValues) error {
	blocks := declaredIn(configuration)
	if len(blocks) == 0 {
		return fmt.Errorf("no block was found in the configuration, so the state was compared with nothing")
	}
	for _, found := range blocks {
		if _, kept := values[found.address()]; !kept {
			return fmt.Errorf("the state has no %s, which the configuration has", found.address())
		}
	}
	if len(values) != len(blocks) {
		return fmt.Errorf("the state has %d entries (%s) and the configuration %d blocks: a block of the configuration "+
			"was not read as one", len(values), strings.Join(slices.Sorted(mapKeysOf(values)), ", "), len(blocks))
	}
	return nil
}

func TestBlocksIn(t *testing.T) {
	t.Parallel()
	const configuration = "provider \"mlflow\" {\n  tracking_uri = \"http://127.0.0.1:1\"\n}\n\n" +
		"resource \"mlflow_experiment\" \"this\" {\n  name = \"a\"\n\n  tags = {\n    team = \"a\"\n  }\n}\n\n" +
		"data \"mlflow_experiment\" \"by_id\" {\n  id = mlflow_experiment.this.id\n}\n\n" +
		// A block on one line, which has no line that ends the first one.
		"data \"mlflow_server\" \"this\" {}\n"
	state := func(addresses ...string) stateValues {
		values := stateValues{}
		for _, address := range addresses {
			values[address] = stateEntry{}
		}
		return values
	}
	tests := []struct {
		name          string
		configuration string
		state         stateValues
		wantErr       string
	}{
		{
			name: "every block", configuration: configuration,
			state: state("mlflow_experiment.this", "data.mlflow_experiment.by_id", "data.mlflow_server.this"),
		},
		{
			name: "the block on one line is not in the state", configuration: configuration,
			state:   state("mlflow_experiment.this", "data.mlflow_experiment.by_id"),
			wantErr: "the state has no data.mlflow_server.this, which the configuration has",
		},
		{
			name: "a resource is not in the state", configuration: configuration,
			state:   state("data.mlflow_experiment.by_id", "data.mlflow_server.this"),
			wantErr: "the state has no mlflow_experiment.this, which the configuration has",
		},
		{
			// Written in a way that is not read as a block.
			name: "the state has what was not read as a block", configuration: configuration + "data \"mlflow_server\" \"again\" { }\n",
			state: state("mlflow_experiment.this", "data.mlflow_experiment.by_id", "data.mlflow_server.this", "data.mlflow_server.again"),
			wantErr: "the state has 4 entries (data.mlflow_experiment.by_id, data.mlflow_server.again, data.mlflow_server.this, " +
				"mlflow_experiment.this) and the configuration 3 blocks",
		},
		{name: "no block", configuration: "provider \"mlflow\" {}\n", state: state(), wantErr: "no block was found in the configuration"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := blocksIn(tc.configuration, tc.state)
			if tc.wantErr == "" {
				if err != nil {
					t.Errorf("blocksIn() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("blocksIn() = %v, want an error with %q", err, tc.wantErr)
			}
		})
	}
	// The attributes of a block are the ones of its own lines, and what a
	// value sets inside is there under the name of its attribute. None is of
	// the provider block.
	got := declaredIn(configuration)
	want := []declared{
		{kind: "resource", typeName: "mlflow_experiment", name: "this", sets: []string{"name", "tags", "tags.team"}},
		{kind: "data", typeName: "mlflow_experiment", name: "by_id", sets: []string{"id"}},
		{kind: "data", typeName: "mlflow_server", name: "this"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("declaredIn() = %+v, want %+v", got, want)
	}
}

// releaseAgent is how the last release names itself in every request it
// sends: the User-Agent of its client. The provider of the working tree
// names another version there.
const releaseAgent = "terraform-provider-mlflow/" + acctest.LastRelease

// sentByTheRelease fails unless the last release sent every request so far,
// and created something: the step that writes the state of the last release
// has to be run by that release, or the test compares the working tree with
// itself.
func sentByTheRelease(requests []acctest.Request) error {
	created := false
	for _, request := range requests {
		if request.Agent != releaseAgent {
			return fmt.Errorf("%s %s was sent by %q in the step of the last release, which names itself %q",
				request.Method, request.Path, request.Agent, releaseAgent)
		}
		created = created || request.Method == http.MethodPost
	}
	if !created {
		return fmt.Errorf("the last release created nothing: %d requests went through the proxy, none of them a POST",
			len(requests))
	}
	return nil
}

// readByTheTree fails unless the requests are those of the last release
// followed by those of another provider, which only read.
func readByTheTree(requests []acctest.Request) error {
	var ofTheRelease, ofTheTree int
	for _, request := range requests {
		switch {
		case request.Agent == releaseAgent && ofTheTree > 0:
			return fmt.Errorf("the last release sent %s %s after the provider of the working tree had begun",
				request.Method, request.Path)
		case request.Agent == releaseAgent:
			ofTheRelease++
		case request.Method != http.MethodGet:
			return fmt.Errorf("the provider of the working tree sent %s %s for a state that the last release wrote "+
				"and a configuration that did not change", request.Method, request.Path)
		default:
			ofTheTree++
		}
	}
	if ofTheRelease == 0 || ofTheTree == 0 {
		return fmt.Errorf("%d requests of the last release and %d of the provider of the working tree went through "+
			"the proxy: one of the two was not seen", ofTheRelease, ofTheTree)
	}
	return nil
}

func TestWhoSent(t *testing.T) {
	t.Parallel()
	const tree = "terraform-provider-mlflow/acctest"
	create := acctest.Request{Method: http.MethodPost, Path: "/api/2.0/mlflow/experiments/create", Agent: releaseAgent}
	read := acctest.Request{Method: http.MethodGet, Path: "/api/2.0/mlflow/experiments/get", Agent: releaseAgent}
	byTree := func(request acctest.Request) acctest.Request {
		request.Agent = tree
		return request
	}
	tests := []struct {
		name     string
		requests []acctest.Request
		// wantFirst and wantSecond are the errors of the checks of the two
		// steps; empty for none.
		wantFirst, wantSecond string
	}{
		{
			name: "the release applies, the tree reads", requests: []acctest.Request{read, create, read, byTree(read), byTree(read)},
			wantFirst: "was sent by \"" + tree + "\" in the step of the last release",
		},
		{
			name: "the release alone", requests: []acctest.Request{read, create, read},
			wantSecond: "3 requests of the last release and 0 of the provider of the working tree",
		},
		{
			// The first step was given the provider of the working tree.
			name: "the tree alone", requests: []acctest.Request{byTree(read), byTree(create), byTree(read)},
			wantFirst:  "GET /api/2.0/mlflow/experiments/get was sent by \"" + tree + "\"",
			wantSecond: "the provider of the working tree sent POST /api/2.0/mlflow/experiments/create",
		},
		{
			name: "the tree writes", requests: []acctest.Request{create, byTree(read), byTree(create)},
			wantFirst:  "was sent by",
			wantSecond: "the provider of the working tree sent POST /api/2.0/mlflow/experiments/create",
		},
		{
			name: "the release comes back", requests: []acctest.Request{create, byTree(read), read},
			wantFirst:  "was sent by",
			wantSecond: "the last release sent GET /api/2.0/mlflow/experiments/get after the provider of the working tree had begun",
		},
		{
			name: "the release only read", requests: []acctest.Request{read, read},
			wantFirst:  "the last release created nothing: 2 requests",
			wantSecond: "2 requests of the last release and 0 of the provider of the working tree",
		},
		{name: "nothing", wantFirst: "the last release created nothing: 0 requests", wantSecond: "0 requests of the last release"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, check := range []struct {
				name string
				got  error
				want string
			}{
				{"sentByTheRelease", sentByTheRelease(tc.requests), tc.wantFirst},
				{"readByTheTree", readByTheTree(tc.requests), tc.wantSecond},
			} {
				switch {
				case check.want == "" && check.got != nil:
					t.Errorf("%s() = %v, want nil", check.name, check.got)
				case check.want != "" && (check.got == nil || !strings.Contains(check.got.Error(), check.want)):
					t.Errorf("%s() = %v, want an error with %q", check.name, check.got, check.want)
				}
			}
		})
	}
	// The release applies and plans, and nothing else has been sent yet.
	if err := sentByTheRelease([]acctest.Request{read, create, read}); err != nil {
		t.Errorf("sentByTheRelease() = %v, want nil", err)
	}
}

func TestRemovedByTheTree(t *testing.T) {
	t.Parallel()
	const (
		tree          = "terraform-provider-mlflow/acctest"
		prefix        = "/mlflow/api/3.0/mlflow/"
		configuration = "resource \"mlflow_role\" \"this\" {\n  name = \"a\"\n}\n\n" +
			"resource \"mlflow_role_permission\" \"this\" {\n  role_id = mlflow_role.this.id\n}\n\n" +
			"resource \"mlflow_role_permission\" \"member\" {\n  role_id = mlflow_role.this.id\n}\n\n" +
			"resource \"mlflow_role_assignment\" \"this\" {\n  role_id = mlflow_role.this.id\n}\n\n" +
			"resource \"mlflow_user_permission\" \"this\" {\n  username = \"b\"\n}\n\n" +
			// Neither is removed with anything else: a user, and what a data
			// source reads.
			"resource \"mlflow_user\" \"this\" {\n  username = \"b\"\n}\n\n" +
			"data \"mlflow_role\" \"this\" {\n  name = mlflow_role.this.name\n}\n"
	)
	sent := func(method, route string) acctest.Request {
		return acctest.Request{Method: method, Path: prefix + route, Agent: tree}
	}
	byRelease := func(request acctest.Request) acctest.Request {
		request.Agent = releaseAgent
		return request
	}
	remove, unassign := sent(http.MethodDelete, "roles/permissions/remove"), sent(http.MethodDelete, "roles/unassign")
	revoke, deleteRole := sent(http.MethodPost, "users/permissions/revoke"), sent(http.MethodDelete, "roles/delete")
	deleteUser := acctest.Request{Method: http.MethodDelete, Path: "/mlflow/api/2.0/mlflow/users/delete", Agent: tree}
	tests := []struct {
		name          string
		configuration string
		requests      []acctest.Request
		want          []string // empty: no error
	}{
		{
			name: "everything, among the reads and the other deletes", configuration: configuration,
			requests: []acctest.Request{
				sent(http.MethodGet, "roles/get"), remove, unassign, remove, revoke, deleteRole, deleteUser,
			},
		},
		{
			// The client sends a delete again that the server answered as busy.
			name: "a request that was repeated", configuration: configuration,
			requests: []acctest.Request{remove, remove, remove, unassign, revoke, revoke, deleteRole},
		},
		{
			name: "one permission of two, and no assignment", configuration: configuration,
			requests: []acctest.Request{remove, revoke, deleteRole, deleteUser},
			want: []string{
				"requests to /api/3.0/mlflow/roles/permissions/remove: 1, and objects of the configuration that such a request removes: 2",
				"requests to /api/3.0/mlflow/roles/unassign: 0, and objects of the configuration that such a request removes: 1",
			},
		},
		{
			// What the release sent is not what the working tree removed, and
			// a read of a route removes nothing.
			name: "requests of the release, and reads", configuration: configuration,
			requests: []acctest.Request{
				byRelease(remove), byRelease(remove), unassign, sent(http.MethodGet, "users/permissions/revoke"), deleteRole,
			},
			want: []string{
				"requests to /api/3.0/mlflow/roles/permissions/remove: 0, and objects of the configuration that such a request removes: 2",
				"requests to /api/3.0/mlflow/users/permissions/revoke: 0, and objects of the configuration that such a request removes: 1",
			},
		},
		{
			name: "the working tree only read", configuration: configuration,
			requests: []acctest.Request{byRelease(remove), sent(http.MethodGet, "roles/get")},
			want: []string{
				"requests to /api/3.0/mlflow/roles/delete: 0", "requests to /api/3.0/mlflow/roles/permissions/remove: 0",
				"requests to /api/3.0/mlflow/roles/unassign: 0", "requests to /api/3.0/mlflow/users/permissions/revoke: 0",
			},
		},
		{
			// The test failed in the step of the release, which then destroys
			// what it created.
			name: "the working tree was not reached", configuration: configuration,
			requests: []acctest.Request{byRelease(sent(http.MethodPost, "roles/create")), byRelease(remove), byRelease(deleteRole)},
		},
		{name: "nothing was sent", configuration: configuration},
		{
			name:          "a configuration without such an object",
			configuration: "resource \"mlflow_user\" \"this\" {\n  username = \"b\"\n}\n", requests: []acctest.Request{deleteUser},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := removedByTheTree(tc.configuration, tc.requests)
			if len(tc.want) == 0 {
				if err != nil {
					t.Errorf("removedByTheTree() = %v, want nil", err)
				}
				return
			}
			for _, want := range tc.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("removedByTheTree() = %v, want it to say %q", err, want)
				}
			}
			if err != nil && strings.Count(err.Error(), "\n") != len(tc.want) {
				t.Errorf("removedByTheTree() = %v, want %d problems", err, len(tc.want))
			}
		})
	}
}
