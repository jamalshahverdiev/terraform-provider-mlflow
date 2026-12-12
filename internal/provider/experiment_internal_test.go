package provider

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// The keys were sent to real servers of the three tested releases with
// set-experiment-tag; accepted says what all three answered.
func TestTagKeyValidator(t *testing.T) {
	t.Parallel()
	tests := []struct {
		key      string
		accepted bool
	}{
		{"team", true},
		{"a_b-c.d e:f/g", true},
		{"mlflow.note.content", true},
		{"a/b/c", true},
		{"a b", true},
		{"a..b", true},
		{"a:b", true},
		{" lead", true},
		{" ", true},
		{"-", true},
		{"_", true},
		{":", true},
		{"ключ ü", true},
		{"١٢", true},
		{"x²", true},
		{strings.Repeat("k", 250), true},
		{strings.Repeat("ü", 250), true},
		{"", false},
		{strings.Repeat("k", 251), false},
		{"bad key!*", false},
		{"a\tb", false},
		{`a\b`, false},
		// A letter and a combining mark: the mark is neither letter nor
		// digit.
		{"e\u0301", false},
		// Names that change when they are read as a path.
		{"../x", false},
		{"..foo", false},
		{".", false},
		{"/abs", false},
		{"a//b", false},
		{"a/", false},
		{"a/./b", false},
		{"a/../b", false},
		{"./a", false},
		{"a/.", false},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprintf("%q", tc.key), func(t *testing.T) {
			t.Parallel()
			if got := validTagKey(tc.key); got != tc.accepted {
				t.Errorf("validTagKey(%q) = %t, and the servers answered %t", tc.key, got, tc.accepted)
			}
			var resp validator.StringResponse
			tagKey{}.ValidateString(t.Context(), validator.StringRequest{
				Path: path.Root("tags").AtMapKey(tc.key), ConfigValue: types.StringValue(tc.key),
			}, &resp)
			if resp.Diagnostics.HasError() == tc.accepted {
				t.Errorf("the validator reports an error: %t, want %t: %v", resp.Diagnostics.HasError(), !tc.accepted, resp.Diagnostics)
			}
			if !tc.accepted && !strings.Contains(printed(resp.Diagnostics), "Invalid tag key") {
				t.Errorf("diagnostics = %s, want the key named as invalid", printed(resp.Diagnostics))
			}
		})
	}
}

// The locations were sent to a real server with experiments/create;
// stored is what experiments/get returned for each.
func TestArtifactLocationValidator(t *testing.T) {
	t.Parallel()
	tests := []struct {
		location string
		stored   string
	}{
		{"s3://bucket/x", "s3://bucket/x"},
		{"s3://bucket/x/", "s3://bucket/x/"},
		{"S3://Bucket/X", "S3://Bucket/X"},
		{"mlflow-artifacts:/custom/place", "mlflow-artifacts:/custom/place"},
		{"dbfs:/x", "dbfs:/x"},
		{"file:///tmp/x", "file:///tmp/x"},
		{"file:/tmp/x", "file:/tmp/x"},
		{"/abs/path", "/abs/path"},
		{"/abs/path/", "/abs/path/"},
		{"/a/../b", "/a/../b"},
		{`C:\x`, `C:\x`},
		// Resolved against the working directory of the server, which was
		// the root of its file system.
		{"relative/path", "/relative/path"},
		{"./x", "/x"},
		{"~/x", "/~/x"},
		{"file:rel", "file:///rel"},
		// Only "file" in lower case is the scheme MLflow knows. In any
		// other spelling it takes the whole for a relative path.
		{"FILE:///tmp/x", "file:///FILE:/tmp/x"},
		{"File:///tmp/x", "file:///File:/tmp/x"},
		{"FILE:/tmp/x", "file:///FILE:/tmp/x"},
		{"FILE:rel", "file:///FILE:rel"},
		{"fIlE:rel", "file:///fIlE:rel"},
		{" s3://b/x", " s3://b/x"},
	}
	for _, tc := range tests {
		t.Run(tc.location, func(t *testing.T) {
			t.Parallel()
			// A location with a space in front is stored as it is, and is
			// refused all the same: it has no scheme the provider can see
			// and does not start at the root.
			wantValid := tc.location == tc.stored && !strings.HasPrefix(tc.location, " ")
			if got := storedAsSent(tc.location); got != wantValid {
				t.Errorf("storedAsSent(%q) = %t, and the server stored %q", tc.location, got, tc.stored)
			}
			var resp validator.StringResponse
			artifactLocation{}.ValidateString(t.Context(), validator.StringRequest{
				Path: path.Root(attrArtifactLocation), ConfigValue: types.StringValue(tc.location),
			}, &resp)
			if resp.Diagnostics.HasError() == wantValid {
				t.Errorf("the validator reports an error: %t, want %t", resp.Diagnostics.HasError(), !wantValid)
			}
		})
	}
	t.Run("empty", func(t *testing.T) {
		t.Parallel()
		// Stored as the server's default, which is not what was sent.
		if storedAsSent("") {
			t.Error("an empty location must be refused")
		}
	})
}

// A value Terraform does not know yet, and no value, are not judged.
func TestValidatorsLeaveUnknownAlone(t *testing.T) {
	t.Parallel()
	validators := map[string]validator.String{
		"tag key": tagKey{}, "artifact location": artifactLocation{}, "model name": modelName{}, "alias": aliasName{},
		"tag of a prompt": notPromptTag{},
	}
	for name, checked := range validators {
		for _, value := range []types.String{types.StringNull(), types.StringUnknown()} {
			var resp validator.StringResponse
			checked.ValidateString(t.Context(), validator.StringRequest{Path: path.Root("x"), ConfigValue: value}, &resp)
			if resp.Diagnostics.HasError() {
				t.Errorf("%s: %s is refused: %v", name, value, resp.Diagnostics)
			}
		}
		if checked.Description(t.Context()) == "" || checked.MarkdownDescription(t.Context()) != checked.Description(t.Context()) {
			t.Errorf("%s: the validator does not describe itself", name)
		}
	}
}

func TestPlansActive(t *testing.T) {
	t.Parallel()
	modifier := plansActive{}
	for _, tc := range []struct {
		name         string
		state, plan  types.String
		wantModified bool
	}{
		{name: "a create", state: types.StringNull(), plan: types.StringUnknown()},
		{name: "active", state: types.StringValue("active"), plan: types.StringValue("active")},
		{name: "deleted on the server", state: types.StringValue("deleted"), plan: types.StringValue("deleted")},
		{name: "deleted, and the plan not known", state: types.StringValue("deleted"), plan: types.StringUnknown()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			resp := planmodifier.StringResponse{PlanValue: tc.plan}
			modifier.PlanModifyString(t.Context(), planmodifier.StringRequest{StateValue: tc.state, PlanValue: tc.plan}, &resp)
			if got := resp.PlanValue; !got.Equal(types.StringValue(client.StageActive)) {
				t.Errorf("planned %s, want \"active\"", got)
			}
			if resp.RequiresReplace || resp.Diagnostics.HasError() {
				t.Errorf("the modifier asks for a replacement (%t) or fails (%v)", resp.RequiresReplace, resp.Diagnostics)
			}
		})
	}
	if modifier.Description(t.Context()) == "" || modifier.MarkdownDescription(t.Context()) != modifier.Description(t.Context()) {
		t.Error("the modifier does not describe itself")
	}
}

func TestTombstoneName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		id   string
		want string
	}{
		{name: "fraud-detection", id: "12", want: "fraud-detection-deleted-12"},
		{name: "a", id: "0", want: "a-deleted-0"},
		// Exactly at the limit: nothing is cut.
		{name: strings.Repeat("n", 245), id: "12", want: strings.Repeat("n", 245) + "-deleted-12"},
		{name: strings.Repeat("n", 246), id: "12", want: strings.Repeat("n", 245) + "-deleted-12"},
		{name: strings.Repeat("n", 256), id: "12", want: strings.Repeat("n", 245) + "-deleted-12"},
		// A longer id leaves less room for the name.
		{name: strings.Repeat("n", 256), id: "1234567", want: strings.Repeat("n", 240) + "-deleted-1234567"},
		// The limit counts characters, as the database does, not bytes; a
		// character is never cut in two.
		{name: strings.Repeat("ü", 256), id: "12", want: strings.Repeat("ü", 245) + "-deleted-12"},
		// A name from before the limit was known, on a server that stores
		// it: still cut to what every database takes.
		{name: strings.Repeat("n", 500), id: "12", want: strings.Repeat("n", 245) + "-deleted-12"},
	}
	for _, tc := range tests {
		got := tombstoneName(tc.name, tc.id)
		if got != tc.want {
			t.Errorf("tombstoneName(%d characters, %q) = %q, want %q", utf8.RuneCountInString(tc.name), tc.id, got, tc.want)
		}
		if length := utf8.RuneCountInString(got); length > maxExperimentNameLength {
			t.Errorf("tombstoneName(%d characters, %q) has %d characters, more than %d",
				utf8.RuneCountInString(tc.name), tc.id, length, maxExperimentNameLength)
		}
		if !utf8.ValidString(got) {
			t.Errorf("tombstoneName(%q, %q) is not valid UTF-8", tc.name, tc.id)
		}
		if !isTombstone(got, tc.id) {
			t.Errorf("isTombstone(%q, %q) = false for the name tombstoneName made", got, tc.id)
		}
	}
}

func TestIsTombstone(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		id   string
		want bool
	}{
		{"fraud-detection-deleted-12", "12", true},
		{"fraud-detection", "12", false},
		// The name of another experiment's tombstone, taken on purpose.
		{"fraud-detection-deleted-12", "2", false},
		{"fraud-detection-deleted-2", "12", false},
		{"fraud-detection-deleted-12-v2", "12", false},
	}
	for _, tc := range tests {
		if got := isTombstone(tc.name, tc.id); got != tc.want {
			t.Errorf("isTombstone(%q, %q) = %t, want %t", tc.name, tc.id, got, tc.want)
		}
	}
}

func TestManagedTags(t *testing.T) {
	t.Parallel()
	tags := func(pairs map[string]string) types.Map {
		elements := map[string]attr.Value{}
		for key, value := range pairs {
			elements[key] = types.StringValue(value)
		}
		return types.MapValueMust(types.StringType, elements)
	}
	null := types.MapNull(types.StringType)
	tests := []struct {
		name     string
		onServer map[string]string
		declared types.Map
		want     types.Map
	}{
		{name: "no tags anywhere", declared: null, want: null},
		{name: "no tags, and an empty map declared", declared: tags(nil), want: tags(nil)},
		{name: "no tags, and tags declared", declared: tags(map[string]string{"team": "a"}), want: tags(nil)},
		{
			name: "tags outside MLflow's namespace are managed, declared or not", declared: null,
			onServer: map[string]string{"team": "a", "empty": ""},
			want:     tags(map[string]string{"team": "a", "empty": ""}),
		},
		{
			name: "tags of MLflow's namespace are left out", declared: null,
			onServer: map[string]string{"mlflow.note.content": "x", "mlflow.experimentType": "y"},
			want:     null,
		},
		{
			name:     "a tag of MLflow's namespace that is declared is managed, with the server's value",
			declared: tags(map[string]string{"mlflow.note.content": "declared"}),
			onServer: map[string]string{"mlflow.note.content": "on the server", "mlflow.experimentType": "y", "team": "a"},
			want:     tags(map[string]string{"mlflow.note.content": "on the server", "team": "a"}),
		},
		{
			name: "the prefix is the namespace, with its period", declared: null,
			onServer: map[string]string{"mlflowish": "kept", "MLFLOW.upper": "kept", "mlflow.": "left out"},
			want:     tags(map[string]string{"mlflowish": "kept", "MLFLOW.upper": "kept"}),
		},
		{
			name: "what is declared is not known yet", declared: types.MapUnknown(types.StringType),
			onServer: map[string]string{"team": "a", "mlflow.note.content": "x"},
			want:     tags(map[string]string{"team": "a"}),
		},
		{name: "what is declared is not known yet, and no tags", declared: types.MapUnknown(types.StringType), want: null},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, diags := managedTags(t.Context(), tc.onServer, tc.declared)
			if diags.HasError() {
				t.Fatal(diags)
			}
			if !got.Equal(tc.want) {
				t.Errorf("managedTags() = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestWorkspaceOfAnObject(t *testing.T) {
	t.Parallel()
	configured, err := client.New(client.Config{TrackingURI: "http://mlflow.example", Workspace: "provider-ws"})
	if err != nil {
		t.Fatal(err)
	}
	unset, err := client.New(client.Config{TrackingURI: "http://mlflow.example"})
	if err != nil {
		t.Fatal(err)
	}
	with, without := capability.ServerInfo{WorkspacesEnabled: true}, capability.ServerInfo{}
	tests := []struct {
		name      string
		info      capability.ServerInfo
		workspace types.String
		want      string
	}{
		{name: "the workspace of the object", info: with, workspace: types.StringValue("team-a"), want: "team-a"},
		{name: "none known: the provider's", info: with, workspace: types.StringNull(), want: "provider-ws"},
		{name: "not known yet: the provider's", info: with, workspace: types.StringUnknown(), want: "provider-ws"},
		// The header would fail every request there; the provider's own
		// workspace is refused by the client before anything is sent.
		{name: "a server without workspaces", info: without, workspace: types.StringValue("default"), want: "provider-ws"},
	}
	for _, tc := range tests {
		if got := inWorkspace(configured, tc.info, tc.workspace).Workspace(); got != tc.want {
			t.Errorf("%s: the client works in %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := inWorkspace(unset, without, types.StringValue("default")).Workspace(); got != "" {
		t.Errorf("a server without workspaces and a provider without one: the client works in %q, want none", got)
	}
	if got := effectiveWorkspace(configured); got != "provider-ws" {
		t.Errorf("effectiveWorkspace = %q, want the provider's", got)
	}
	if got := effectiveWorkspace(unset); got != client.DefaultWorkspace {
		t.Errorf("effectiveWorkspace = %q, want the server's default", got)
	}
}

func TestExperimentImportID(t *testing.T) {
	t.Parallel()
	experiment := client.Experiment{ID: "12", Workspace: "team-a"}
	if got := experimentImportID(capability.ServerInfo{WorkspacesEnabled: true}, experiment); got != "team-a/12" {
		t.Errorf("with workspaces: %q, want team-a/12", got)
	}
	// A server without workspaces reports "default" for every experiment
	// and takes no workspace in an import ID.
	experiment.Workspace = client.DefaultWorkspace
	if got := experimentImportID(capability.ServerInfo{}, experiment); got != "12" {
		t.Errorf("without workspaces: %q, want 12", got)
	}
	if got := experimentKind.importCommand("team-a/12"); got != "terraform import mlflow_experiment.<name> team-a/12" {
		t.Errorf("importCommand = %q", got)
	}
	// The provider runs under either CLI and is not told which.
	if !strings.Contains(importCommandNote, "`tofu import`") {
		t.Errorf("the note after the command does not name the command of OpenTofu: %q", importCommandNote)
	}
}

// flags are what an attribute is to Terraform.
type flags struct {
	required, optional, computed, sensitive bool
}

// The schema of the experiment, attribute by attribute: a change of a flag
// changes what Terraform lets a configuration do and what a state means,
// and has to be made on purpose.
func TestExperimentSchemas(t *testing.T) {
	t.Parallel()
	var managed resource.SchemaResponse
	newExperimentResource().Schema(t.Context(), resource.SchemaRequest{}, &managed)
	got := map[string]flags{}
	for name, attribute := range managed.Schema.Attributes {
		got[name] = flags{attribute.IsRequired(), attribute.IsOptional(), attribute.IsComputed(), attribute.IsSensitive()}
	}
	want := map[string]flags{
		"id":                {computed: true},
		"name":              {required: true},
		"artifact_location": {optional: true, computed: true},
		"tags":              {optional: true},
		"force_destroy":     {optional: true, computed: true},
		"workspace":         {optional: true, computed: true},
		"lifecycle_stage":   {computed: true},
		"creation_time":     {computed: true},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the resource has\n  %v\nwant\n  %v", got, want)
	}
	// Renamed with every rename, it would be noise in every plan.
	if _, found := got["last_update_time"]; found {
		t.Error("the resource must not have last_update_time")
	}

	var looked datasource.SchemaResponse
	newExperimentDataSource().Schema(t.Context(), datasource.SchemaRequest{}, &looked)
	got = map[string]flags{}
	for name, attribute := range looked.Schema.Attributes {
		got[name] = flags{attribute.IsRequired(), attribute.IsOptional(), attribute.IsComputed(), attribute.IsSensitive()}
	}
	want = map[string]flags{
		"id":                {optional: true, computed: true},
		"name":              {optional: true, computed: true},
		"workspace":         {optional: true, computed: true},
		"artifact_location": {computed: true},
		"lifecycle_stage":   {computed: true},
		"creation_time":     {computed: true},
		"last_update_time":  {computed: true},
		"tags":              {computed: true},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the data source has\n  %v\nwant\n  %v", got, want)
	}
}

// What `terraform validate` refuses in an experiment, without a server.
func TestValidateExperimentConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		config  attributes
		wantErr string // empty: valid
	}{
		{name: "a name", config: attributes{"name": "fraud-detection"}},
		{name: "a name of 256 characters", config: attributes{"name": strings.Repeat("n", 256)}},
		{name: "a name of 256 characters of two bytes each", config: attributes{"name": strings.Repeat("ü", 256)}},
		{
			name: "a name of 257 characters", config: attributes{"name": strings.Repeat("n", 257)},
			wantErr: "UTF-8 character count must be between 1 and 256, got: 257",
		},
		{name: "an empty name", config: attributes{"name": ""}, wantErr: "UTF-8 character count must be between 1 and 256, got: 0"},
		{name: "a name that is not known yet", config: attributes{"name": unknown{}}},
		{
			name:   "tags, one empty, one of MLflow's namespace",
			config: attributes{"name": "n", "tags": map[string]string{"team": "a", "empty": "", "mlflow.note.content": "x"}},
		},
		{
			name:   "a tag value of 5000 characters",
			config: attributes{"name": "n", "tags": map[string]string{"long": strings.Repeat("ü", 5000)}},
		},
		{
			name:    "a tag value of 5001 characters",
			config:  attributes{"name": "n", "tags": map[string]string{"long": strings.Repeat("v", 5001)}},
			wantErr: "UTF-8 character count must be at most 5000, got: 5001",
		},
		{
			name:    "a tag value of 5001 characters of two bytes each",
			config:  attributes{"name": "n", "tags": map[string]string{"long": strings.Repeat("ü", 5001)}},
			wantErr: "UTF-8 character count must be at most 5000, got: 5001",
		},
		{
			// What `tags = { owner = var.owner }` is when the variable is
			// null. MLflow has no tag without a value.
			name:    "a tag whose value is null",
			config:  attributes{"name": "n", "tags": map[string]any{"owner": nil, "team": "a"}},
			wantErr: "Null Map Value: This attribute contains a null value.",
		},
		{
			name:   "a tag whose value is not known yet",
			config: attributes{"name": "n", "tags": map[string]any{"owner": unknown{}, "team": "a"}},
		},
		{
			name:    "a tag key the server refuses",
			config:  attributes{"name": "n", "tags": map[string]string{"bad key!*": "v"}},
			wantErr: `Invalid tag key: The key "bad key!*" must have 1 to 250 characters`,
		},
		{
			name:    "an empty tag key",
			config:  attributes{"name": "n", "tags": map[string]string{"": "v"}},
			wantErr: `Invalid tag key: The key "" must have 1 to 250 characters`,
		},
		{name: "a location with a scheme", config: attributes{"name": "n", "artifact_location": "s3://bucket/prefix"}},
		{
			name:    "a relative location",
			config:  attributes{"name": "n", "artifact_location": "relative/path"},
			wantErr: `Invalid artifact location: The value "relative/path" must be a URI with a scheme`,
		},
		{
			name:    "an empty location",
			config:  attributes{"name": "n", "artifact_location": ""},
			wantErr: `Invalid artifact location: The value "" must be a URI with a scheme`,
		},
		{name: "an empty workspace", config: attributes{"name": "n", "workspace": ""}, wantErr: "string length must be at least 1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mlflow := newProtocol(t)
			diagnostics := mlflow.validateResource(experimentType, tc.config)
			got := texts(diagnostics)
			switch {
			case tc.wantErr == "" && got != "":
				t.Errorf("diagnostics = %q, want a valid configuration", got)
			case tc.wantErr != "" && !strings.Contains(got, tc.wantErr):
				t.Errorf("diagnostics = %q, want them to contain %q", got, tc.wantErr)
			}
		})
	}
}

// The data source takes a name or an id, never both and never neither.
func TestValidateExperimentDataSourceConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		config  attributes
		wantErr string // empty: valid
	}{
		{name: "a name", config: attributes{"name": "fraud-detection"}},
		{name: "an id", config: attributes{"id": "12"}},
		{name: "a name and a workspace", config: attributes{"name": "fraud-detection", "workspace": "team-a"}},
		{name: "neither", config: attributes{}, wantErr: "Exactly one of these attributes must be configured: [id,name]"},
		{
			name: "both", config: attributes{"name": "fraud-detection", "id": "12"},
			wantErr: "Exactly one of these attributes must be configured: [id,name]",
		},
		{name: "only a workspace", config: attributes{"workspace": "team-a"}, wantErr: "Exactly one of these attributes"},
		{name: "an empty name", config: attributes{"name": ""}, wantErr: "string length must be at least 1"},
		{name: "an empty id", config: attributes{"id": ""}, wantErr: "string length must be at least 1"},
		{
			name: "an empty workspace", config: attributes{"name": "fraud-detection", "workspace": ""},
			wantErr: "Attribute workspace string length must be at least 1",
		},
		// Judged when the value is known.
		{name: "an id that is not known yet", config: attributes{"id": unknown{}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mlflow := newProtocol(t)
			got := texts(mlflow.validateDataSource(experimentType, tc.config))
			switch {
			case tc.wantErr == "" && got != "":
				t.Errorf("diagnostics = %q, want a valid configuration", got)
			case tc.wantErr != "" && !strings.Contains(got, tc.wantErr):
				t.Errorf("diagnostics = %q, want them to contain %q", got, tc.wantErr)
			}
		})
	}
}
