package provider

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// The names were sent to real servers of the three tested releases with
// registered-models/create; accepted says what they answered. The one name
// the releases disagree about is "*": the newest refuses it under the
// basic-auth app, and the validation refuses it everywhere.
func TestModelNameValidator(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		accepted bool
	}{
		{"fraud-detection", true},
		{"a b", true},
		{" lead", true},
		{"trail ", true},
		{". ", true},
		{" .", true},
		{"a.", true},
		{".a", true},
		{"a..", true},
		{`a\b`, true},
		{"%", true},
		{"q'uote", true},
		{`q"dq`, true},
		{"ünï", true},
		{"latest", true},
		{"probe\nnewline", true},
		{"probe\ttab", true},
		// A character that is no space to the server, in a name that is
		// nothing else.
		{"\u200b", true},
		{"\ufeff", true},
		{"a\u001c", true},
		{strings.Repeat("n", 255), true},
		{strings.Repeat("ü", 255), true},
		{"", false},
		// Refused as a missing name: nothing is left when the white space
		// around it is cut, which to the server includes these.
		{" ", false},
		{"  ", false},
		{"\t", false},
		{"\u00a0", false},
		{"\u0085", false},
		{"\u2028", false},
		{"\u001c", false},
		{"\u001c\u001f", false},
		{"a/b", false},
		{"a:b", false},
		// Names that change when they are read as a path.
		{".", false},
		{"..", false},
		{"...", false},
		{"..a", false},
		{"*", false},
		// With the auth app on PostgreSQL the server stores such a model
		// and answers with an error.
		{strings.Repeat("n", 256), false},
		{strings.Repeat("ü", 256), false},
	}
	for _, tc := range tests {
		if got := validModelName(tc.name); got != tc.accepted {
			t.Errorf("validModelName(%q) = %t, and the servers answered %t", tc.name, got, tc.accepted)
		}
	}
}

// The aliases were sent to real servers of the three tested releases with
// registered-models/alias; accepted says what all of them answered.
func TestAliasValidator(t *testing.T) {
	t.Parallel()
	tests := []struct {
		alias    string
		accepted bool
	}{
		{"champion", true},
		{"UPPER", true},
		{"a_b-c", true},
		{"1", true},
		{"-", true},
		{"_", true},
		{"v", true},
		{"v1a", true},
		// Letters and digits of other scripts.
		{"чемпион", true},
		{"冠军", true},
		{"é", true},
		{"١٢", true},
		{"x²", true},
		{"Ⅷ", true},
		// "v" and a number that is no decimal digit.
		{"v²", true},
		{"vⅧ", true},
		{strings.Repeat("a", 255), true},
		{strings.Repeat("ü", 255), true},
		{"", false},
		{"with space", false},
		{"a.b", false},
		{"a/b", false},
		{"a:b", false},
		{"a@b", false},
		{"a\nb", false},
		{"ab\n", false},
		// A letter and a combining mark: the mark is neither letter nor
		// digit.
		{"e\u0301", false},
		{"a\u200db", false},
		{"latest", false},
		{"LATEST", false},
		{"LaTeSt", false},
		{"v1", false},
		{"V12", false},
		// The digits of another script make a version number too.
		{"v١٢", false},
		{strings.Repeat("a", 256), false},
	}
	for _, tc := range tests {
		if got := validAlias(tc.alias); got != tc.accepted {
			t.Errorf("validAlias(%q) = %t, and the servers answered %t", tc.alias, got, tc.accepted)
		}
	}
	// The server makes the alias lower case and compares; a character that
	// only folds to one of "latest" is another alias to it.
	if !validAlias("lateſt") {
		t.Error(`"lateſt", with a long s, is refused: the server lowers the case and does not fold it`)
	}
}

// flagsOf reads what each attribute of a schema is to Terraform.
func flagsOf[A interface {
	IsRequired() bool
	IsOptional() bool
	IsComputed() bool
	IsSensitive() bool
}](attributes map[string]A) map[string]flags {
	got := map[string]flags{}
	for name, attribute := range attributes {
		got[name] = flags{attribute.IsRequired(), attribute.IsOptional(), attribute.IsComputed(), attribute.IsSensitive()}
	}
	return got
}

// The schemas of the registry, attribute by attribute: a change of a flag
// changes what Terraform lets a configuration do and what a state means,
// and has to be made on purpose.
func TestRegistrySchemas(t *testing.T) {
	t.Parallel()
	var model, alias resource.SchemaResponse
	newRegisteredModelResource().Schema(t.Context(), resource.SchemaRequest{}, &model)
	newRegisteredModelAliasResource().Schema(t.Context(), resource.SchemaRequest{}, &alias)
	var looked datasource.SchemaResponse
	newRegisteredModelDataSource().Schema(t.Context(), datasource.SchemaRequest{}, &looked)

	tests := []struct {
		name string
		got  map[string]flags
		want map[string]flags
	}{
		{
			name: "the registered model", got: flagsOf(model.Schema.Attributes),
			want: map[string]flags{
				"name":               {required: true},
				"description":        {optional: true},
				"tags":               {optional: true},
				"force_destroy":      {optional: true, computed: true},
				"workspace":          {optional: true, computed: true},
				"creation_timestamp": {computed: true},
			},
		},
		{
			name: "the alias", got: flagsOf(alias.Schema.Attributes),
			want: map[string]flags{
				"name":                     {required: true},
				"alias":                    {required: true},
				"version":                  {required: true},
				"workspace":                {optional: true, computed: true},
				"model_creation_timestamp": {computed: true},
			},
		},
		{
			name: "the data source", got: flagsOf(looked.Schema.Attributes),
			want: map[string]flags{
				"name":                   {required: true},
				"workspace":              {optional: true, computed: true},
				"description":            {computed: true},
				"tags":                   {computed: true},
				"aliases":                {computed: true},
				"latest_version":         {computed: true},
				"creation_timestamp":     {computed: true},
				"last_updated_timestamp": {computed: true},
			},
		},
	}
	for _, tc := range tests {
		if fmt.Sprint(tc.got) != fmt.Sprint(tc.want) {
			t.Errorf("%s has\n  %v\nwant\n  %v", tc.name, tc.got, tc.want)
		}
		// The name is the identity of a model, and it can change; an alias
		// is the name of its model, its own and the workspace. An id would
		// be a copy of them.
		if _, found := tc.got["id"]; found {
			t.Errorf("%s must not have an id", tc.name)
		}
	}
	// Moved by every version that is registered, it would be noise in
	// every plan.
	if _, found := flagsOf(model.Schema.Attributes)["last_updated_timestamp"]; found {
		t.Error("the resource must not have last_updated_timestamp")
	}
}

// What `terraform validate` refuses in a registered model, an alias and
// the data source, without a server.
func TestValidateRegistryConfig(t *testing.T) {
	t.Parallel()
	validate := func(mlflow *protocol, typeName string, config attributes) string {
		return texts(mlflow.validateResource(typeName, config))
	}
	alias := func(changes attributes) attributes {
		config := attributes{"name": "fraud-detection", "alias": "champion", "version": int64(1)}
		maps.Copy(config, changes)
		return config
	}
	tests := []struct {
		name     string
		typeName string
		// source makes the block a data source.
		source  bool
		config  attributes
		wantErr string // empty: valid
	}{
		{name: "a model with a name", typeName: modelType, config: attributes{"name": "fraud-detection"}},
		{name: "a model name of 255 characters", typeName: modelType, config: attributes{"name": strings.Repeat("ü", 255)}},
		{
			name: "a model name of 256 characters", typeName: modelType, config: attributes{"name": strings.Repeat("n", 256)},
			wantErr: "Invalid model name: The name \"" + strings.Repeat("n", 256) + "\" must have 1 to 255 characters",
		},
		{name: "an empty model name", typeName: modelType, config: attributes{"name": ""}, wantErr: `Invalid model name: The name ""`},
		{name: "a model name of spaces", typeName: modelType, config: attributes{"name": "  "}, wantErr: "that are not all white space"},
		{name: "a model name with a slash", typeName: modelType, config: attributes{"name": "a/b"}, wantErr: "without a slash (/) or a colon (:)"},
		{name: "a model name with a colon", typeName: modelType, config: attributes{"name": "a:b"}, wantErr: "Invalid model name"},
		{name: "a model named with two periods", typeName: modelType, config: attributes{"name": ".."}, wantErr: `nor start with ".."`},
		{
			name: "a model named with a star", typeName: modelType, config: attributes{"name": "*"},
			wantErr: `must not be "*", which MLflow's basic-auth app keeps for permissions on every model`,
		},
		{name: "a model name that is not known yet", typeName: modelType, config: attributes{"name": unknown{}}},
		{
			name: "a description", typeName: modelType,
			config: attributes{"name": "n", "description": strings.Repeat("ü", 5000)},
		},
		{
			// The server stores an empty description as none, which no
			// configuration with one could ever match.
			name: "an empty description", typeName: modelType, config: attributes{"name": "n", "description": ""},
			wantErr: "Attribute description UTF-8 character count must be between 1 and 5000, got: 0",
		},
		{name: "a description of a space", typeName: modelType, config: attributes{"name": "n", "description": " "}},
		{
			name: "a description of 5001 characters", typeName: modelType,
			config:  attributes{"name": "n", "description": strings.Repeat("ü", 5001)},
			wantErr: "UTF-8 character count must be between 1 and 5000, got: 5001",
		},
		{
			name: "tags, one empty, one of MLflow's namespace", typeName: modelType,
			config: attributes{"name": "n", "tags": map[string]string{"team": "a", "empty": "", "mlflow.note.content": "x"}},
		},
		{
			name: "the tag that makes a prompt of a model", typeName: modelType,
			config:  attributes{"name": "n", "tags": map[string]string{"mlflow.prompt.is_prompt": "true"}},
			wantErr: `A tag of a prompt: The key "mlflow.prompt.is_prompt" must not start with "mlflow.prompt."`,
		},
		{
			name: "another tag of a prompt", typeName: modelType,
			config:  attributes{"name": "n", "tags": map[string]string{"mlflow.prompt.text": "hello"}},
			wantErr: "so setting one turns the model into a prompt",
		},
		{
			name: "a tag that only starts like the namespace of prompts", typeName: modelType,
			config: attributes{"name": "n", "tags": map[string]string{"mlflow.prompts": "x", "mlflow.promptly": "y"}},
		},
		{
			name: "a tag value of 5001 characters", typeName: modelType,
			config:  attributes{"name": "n", "tags": map[string]string{"long": strings.Repeat("ü", 5001)}},
			wantErr: "UTF-8 character count must be at most 5000, got: 5001",
		},
		{
			name: "a tag whose value is null", typeName: modelType,
			config:  attributes{"name": "n", "tags": map[string]any{"owner": nil}},
			wantErr: "Null Map Value",
		},
		{
			name: "a tag key the server refuses", typeName: modelType,
			config:  attributes{"name": "n", "tags": map[string]string{"bad key!*": "v"}},
			wantErr: `Invalid tag key: The key "bad key!*"`,
		},
		{name: "an empty workspace of a model", typeName: modelType, config: attributes{"name": "n", "workspace": ""}, wantErr: "string length must be at least 1"},

		{name: "an alias", typeName: aliasType, config: alias(nil)},
		{name: "an alias in another script", typeName: aliasType, config: alias(attributes{"alias": "чемпион"})},
		{name: "an alias with a space", typeName: aliasType, config: alias(attributes{"alias": "with space"}), wantErr: `Invalid alias: The alias "with space" must have 1 to 255 characters, only letters, digits`},
		{name: "the alias of the newest version", typeName: aliasType, config: alias(attributes{"alias": "Latest"}), wantErr: `must not be "latest" in any spelling`},
		{name: "the alias of a version number", typeName: aliasType, config: alias(attributes{"alias": "v3"}), wantErr: `must not be "v" or "V" followed only by digits`},
		{name: "an empty alias", typeName: aliasType, config: alias(attributes{"alias": ""}), wantErr: `Invalid alias: The alias ""`},
		{name: "an alias that is not known yet", typeName: aliasType, config: alias(attributes{"alias": unknown{}})},
		{name: "version 0", typeName: aliasType, config: alias(attributes{"version": int64(0)}), wantErr: "Attribute version value must be at least 1, got: 0"},
		{name: "a negative version", typeName: aliasType, config: alias(attributes{"version": int64(-1)}), wantErr: "must be at least 1"},
		{name: "a version that is not known yet", typeName: aliasType, config: alias(attributes{"version": unknown{}})},
		{name: "an alias of a model name the server refuses", typeName: aliasType, config: alias(attributes{"name": "a/b"}), wantErr: "Invalid model name"},
		{name: "an empty workspace of an alias", typeName: aliasType, config: alias(attributes{"workspace": ""}), wantErr: "string length must be at least 1"},

		{name: "a data source with a name", typeName: modelType, source: true, config: attributes{"name": "fraud-detection"}},
		{
			name: "a data source with a name and a workspace", typeName: modelType, source: true,
			config: attributes{"name": "fraud-detection", "workspace": "team-a"},
		},
		{name: "a data source with an empty name", typeName: modelType, source: true, config: attributes{"name": ""}, wantErr: "string length must be at least 1"},
		{
			name: "a data source with an empty workspace", typeName: modelType, source: true,
			config:  attributes{"name": "fraud-detection", "workspace": ""},
			wantErr: "Attribute workspace string length must be at least 1",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mlflow := newProtocol(t)
			got := validate(mlflow, tc.typeName, tc.config)
			if tc.source {
				got = texts(mlflow.validateDataSource(tc.typeName, tc.config))
			}
			switch {
			case tc.wantErr == "" && got != "":
				t.Errorf("diagnostics = %q, want a valid configuration", got)
			case tc.wantErr != "" && !strings.Contains(got, tc.wantErr):
				t.Errorf("diagnostics = %q, want them to contain %q", got, tc.wantErr)
			}
		})
	}
}

func TestRegistryImportIDs(t *testing.T) {
	t.Parallel()
	with, without := capability.ServerInfo{WorkspacesEnabled: true}, capability.ServerInfo{}
	if got := modelImportID(with, "team-a", "fraud-detection"); got != "team-a/fraud-detection" {
		t.Errorf("a model with workspaces: %q", got)
	}
	// A server without workspaces takes no workspace in an import ID.
	if got := modelImportID(without, client.DefaultWorkspace, "fraud-detection"); got != "fraud-detection" {
		t.Errorf("a model without workspaces: %q", got)
	}
	if got := aliasImportID(with, "team-a", "fraud-detection", "champion"); got != "team-a/fraud-detection/champion" {
		t.Errorf("an alias with workspaces: %q", got)
	}
	if got := aliasImportID(without, client.DefaultWorkspace, "fraud-detection", "champion"); got != "fraud-detection/champion" {
		t.Errorf("an alias without workspaces: %q", got)
	}
	commands := map[kind]string{
		experimentKind:      "terraform import mlflow_experiment.<name> x",
		registeredModelKind: "terraform import mlflow_registered_model.<name> x",
		aliasKind:           "terraform import mlflow_registered_model_alias.<name> x",
	}
	for what, want := range commands {
		if got := what.importCommand("x"); got != want {
			t.Errorf("importCommand of the %s = %q, want %q", what.noun, got, want)
		}
	}

	parts := []struct {
		id          string
		least, most int
		want        []string
	}{
		{"fraud-detection", 1, 2, []string{"fraud-detection"}},
		{"team-a/fraud-detection", 1, 2, []string{"team-a", "fraud-detection"}},
		{"a/b/c", 1, 2, nil},
		{"", 1, 2, nil},
		{"team-a/", 1, 2, nil},
		{"/fraud-detection", 1, 2, nil},
		{"fraud-detection/champion", 2, 3, []string{"fraud-detection", "champion"}},
		{"team-a/fraud-detection/champion", 2, 3, []string{"team-a", "fraud-detection", "champion"}},
		{"fraud-detection", 2, 3, nil},
		{"a//c", 2, 3, nil},
		{"a/b/c/d", 2, 3, nil},
	}
	for _, tc := range parts {
		got, ok := splitImportID(tc.id, tc.least, tc.most)
		if ok != (tc.want != nil) || !slices.Equal(got, tc.want) {
			t.Errorf("splitImportID(%q, %d, %d) = %v, %t; want %v", tc.id, tc.least, tc.most, got, ok, tc.want)
		}
	}
}

// What a kind of object puts into the sentences that are the same for all
// of them: who the workspace of a failed request belonged to, and what the
// basic-auth app lets a user change.
func TestExplain(t *testing.T) {
	t.Parallel()
	c, err := client.New(client.Config{TrackingURI: "http://mlflow.example"})
	if err != nil {
		t.Fatal(err)
	}
	if got := workspaceOf(c, capability.ServerInfo{}); got != client.DefaultWorkspace {
		t.Errorf("without workspaces the workspace is %q, want the default one", got)
	}
	if got := workspaceOf(c.InWorkspace("team-a"), capability.ServerInfo{}); got != client.DefaultWorkspace {
		t.Errorf("without workspaces the workspace is %q, whatever the client names; want the default one", got)
	}
	if got := workspaceOf(c.InWorkspace("team-a"), capability.ServerInfo{WorkspacesEnabled: true}); got != "team-a" {
		t.Errorf("with workspaces the workspace is %q, want the one of the client", got)
	}
	if got := workspaceOf(c, capability.ServerInfo{WorkspacesEnabled: true}); got != client.DefaultWorkspace {
		t.Errorf("with workspaces and none chosen the workspace is %q, want the default one", got)
	}

	plain := errors.New("no class at all")
	tests := []struct {
		what   kind
		origin workspaceOrigin
		want   string
	}{
		{experimentKind, workspaceOfState, "The experiment is kept in the Terraform state. If the workspace was renamed or deleted, or the experiment was moved to another one"},
		{registeredModelKind, workspaceOfState, "The registered model is kept in the Terraform state. If the workspace was renamed or deleted, or the registered model was moved to another one"},
		{aliasKind, workspaceOfState, "The alias is kept in the Terraform state. If the workspace was renamed or deleted, or its registered model was moved to another one"},
		{aliasKind, workspaceOfResource, "The workspace is the one the workspace attribute of this resource names."},
		{registeredModelKind, workspaceOfDataSource, "The workspace is the one the workspace attribute of this data source names."},
		{aliasKind, workspaceOfImportID, "The workspace is the one the import ID names, in front of the slash."},
		{registeredModelKind, workspaceOfProvider, "The workspace is the one of the provider configuration"},
	}
	for _, tc := range tests {
		if got := tc.what.originText(tc.origin); !strings.HasPrefix(got, tc.want) {
			t.Errorf("originText of the %s = %q, want it to start with %q", tc.what.noun, got, tc.want)
		}
		if got := tc.what.explain(plain, tc.origin); got != plain.Error() {
			t.Errorf("explain adds to an error it has nothing to say about: %q", got)
		}
	}
	if got := modelRefusal(capability.ServerInfo{AuthEnabled: true}, plain, workspaceOfState); got != plain.Error() {
		t.Errorf("modelRefusal adds to an error that is no refusal of the server: %q", got)
	}
}
