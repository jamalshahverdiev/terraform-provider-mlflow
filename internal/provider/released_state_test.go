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
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// releasedConfiguration has every resource and data source of the last
// release (acctest.LastRelease). Between its blocks, every attribute which
// that release lets a configuration set is set, and each resource that has
// attributes a configuration may leave out is there a second time without
// any of them: a default that changes shows in a configuration that leaves
// the attribute out, and in no other. The test holds both to what the
// installed release says it takes (covers), and a test of the repository
// holds the blocks to the changelog: a resource that a release brought and
// that is not here fails it.
//
// The lines that depend on the place are filled in: the workspace where the
// place has one, and the artifact location where the server takes one.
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
`

// released is what releasedConfiguration is filled in with.
type released struct {
	// Name is the name of the experiment, the registered model and the
	// webhook, and Versioned the model of the alias, which has versions.
	Name, Versioned string
	URL, Secret     string
	// Workspace and Location are whole lines, or empty.
	Workspace, Location string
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
// manage a webhook under the auth app. Nothing of a state depends on the
// database of the server.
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
	// sets are the attributes the block gives a value.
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
)

// declaredIn reads the blocks of a configuration that is formatted as the CLI
// formats one. Text that it does not take for a block or an attribute is
// missed by the checks that use it, and fails them.
func declaredIn(configuration string) []declared {
	var (
		blocks []declared
		open   bool
	)
	for line := range strings.SplitSeq(configuration, "\n") {
		if start := blockStart.FindStringSubmatch(line); start != nil {
			blocks = append(blocks, declared{kind: start[1], typeName: start[2], name: start[3]})
			open = start[4] == ""
			continue
		}
		if line == "}" {
			open = false
		}
		if set := attributeSet.FindStringSubmatch(line); set != nil && open {
			last := &blocks[len(blocks)-1]
			last.sets = append(last.sets, set[1])
		}
	}
	return blocks
}

// covers says what of a release the configurations leave out: a resource or
// a data source, an attribute that a configuration can set and that no
// block sets, and a resource that is nowhere without the attributes a
// configuration may leave out. The configurations are the ones of the
// places, which set different attributes. The schema is the one the
// installed release gave, so this follows the release and not the tree.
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
			attributes := part.schemas[name].Block.Attributes
			var optional []string
			for _, attribute := range slices.Sorted(mapKeysOf(attributes)) {
				if !attributes[attribute].Required && !attributes[attribute].Optional {
					continue
				}
				if attributes[attribute].Optional {
					optional = append(optional, attribute)
				}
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
		bare     = "resource \"mlflow_thing\" \"bare\" {\n  name = \"c\"\n}\n\n"
		link     = "resource \"mlflow_link\" \"this\" {\n  name = mlflow_thing.this.name\n}\n\n"
		byName   = "data \"mlflow_thing\" \"this\" {\n  name = mlflow_thing.this.name\n}\n\n"
		byID     = "data \"mlflow_thing\" \"by_id\" {\n  id = mlflow_thing.this.id\n}\n\n"
		server   = "data \"mlflow_server\" \"this\" {}\n"
		named    = `workspace = "w"`
		located  = `location = "s3://bucket"`
		notThere = "resource \"mlflow_other\" \"this\" {\n  name = \"d\"\n}\n\n"
	)
	inWorkspace, elsewhere := fmt.Sprintf(full, named), fmt.Sprintf(full, located)
	rest := bare + link + byName + byID + server
	tests := []struct {
		name           string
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
			name:           "no block without the attributes that may be left out",
			configurations: []string{inWorkspace + link + byName + byID + server, elsewhere + link + byName + byID + server},
			want: []string{"every `resource \"mlflow_thing\"` sets one of description, location, workspace: one block has to " +
				"leave out all"},
		},
		{
			// The block of the one place that leaves the line of the place
			// out is the bare one of a resource with nothing else to leave out.
			name: "a block that is bare in one of the places",
			configurations: []string{
				"resource \"mlflow_thing\" \"this\" {\n  name = \"a\"\n  " + named + "\n  " + located + "\n  description = \"b\"\n}\n" +
					link + byName + byID + server,
				"resource \"mlflow_thing\" \"this\" {\n  name = \"a\"\n  \n}\n" + link + byName + byID + server,
			},
		},
		{
			name:           "a data source is read in one way only, and one is not there",
			configurations: []string{inWorkspace + bare + link + byName, elsewhere},
			want: []string{
				"no `data \"mlflow_thing\"` sets id, which the release lets a configuration set",
				"there is no `data \"mlflow_server\"`, which the release has",
			},
		},
		{
			name:           "a resource of the release is not there, and one is there that the release does not have",
			configurations: []string{inWorkspace + elsewhere + bare + byName + byID + server + notThere},
			want: []string{
				"there is no `resource \"mlflow_link\"`, which the release has",
				"there is a `resource \"mlflow_other\"`, which the release does not have",
			},
		},
		{
			name: "nothing",
			want: []string{
				"there is no `resource \"mlflow_link\"`", "there is no `resource \"mlflow_thing\"`",
				"there is no `data \"mlflow_server\"`", "there is no `data \"mlflow_thing\"`",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := covers(schema, tc.configurations...)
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
// created.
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
	// What the places apply between them is all the release takes, whichever
	// of them this lane has.
	everywhere := make([]string, 0, len(releasedPlaces()))
	for _, where := range releasedPlaces() {
		everywhere = append(everywhere, released{}.in(where.ownWorkspace, where.name).configuration(t))
	}
	if err := covers(release.Schema, everywhere...); err != nil {
		t.Fatal(err)
	}

	for _, where := range places {
		t.Run(where.name, func(t *testing.T) {
			s, sent := where.open(t, acctest.Use(t, where.server)).through(t)
			inbox := acctest.NewInbox(t)
			values := released{
				Name: acctest.RandomName("released"), Versioned: acctest.RandomName("released-versions"),
				URL: inbox.URL, Secret: acctest.RandomName("secret"),
			}.in(s.named, s.workspace)
			s.modelWithVersions(t, values.Versioned, 2)
			configuration, bare := s.provider+values.configuration(t), values.Name+"-bare"

			tags := map[string]string{"team": "a", "empty": "", "mlflow.note.content": "Written by the last release."}
			holds := []statecheck.StateCheck{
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
			}
			var asReleased stateValues
			nothing := []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}

			resource.Test(t, resource.TestCase{
				CheckDestroy: all(s.checkDestroyed, s.modelsDestroyed, s.webhooksDestroyed),
				Steps: []resource.TestStep{
					{
						ExternalProviders: release.Providers,
						Config:            configuration,
						ConfigStateChecks: append(slices.Clone(holds),
							asReleased.remembered(release.Address), hasEveryBlock(configuration)),
						Check: all(s.signsWith(t, inbox, values.Name, values.Secret), func(*terraform.State) error {
							return sentByTheRelease(sent())
						}),
					},
					{
						ProtoV6ProviderFactories: acctest.ProviderFactories(),
						Config:                   configuration,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: nothing, PostApplyPreRefresh: nothing, PostApplyPostRefresh: nothing,
						},
						ConfigStateChecks: append(slices.Clone(holds), asReleased.unchanged(upgraded)),
						Check: all(s.signsWith(t, inbox, values.Name, values.Secret), func(*terraform.State) error {
							return readByTheTree(sent())
						}),
					},
				},
			})
		})
	}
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
	// The attributes of a block are the ones of its own lines, not those of
	// a map inside it, and none of the provider block.
	got := declaredIn(configuration)
	want := []declared{
		{kind: "resource", typeName: "mlflow_experiment", name: "this", sets: []string{"name", "tags"}},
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
