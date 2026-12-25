package provider

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

func providerSchema(t *testing.T) provider.SchemaResponse {
	t.Helper()
	var resp provider.SchemaResponse
	New("test")().Schema(t.Context(), provider.SchemaRequest{}, &resp)
	return resp
}

func TestProviderSchema(t *testing.T) {
	t.Parallel()
	resp := providerSchema(t)
	if diags := resp.Schema.ValidateImplementation(t.Context()); diags.HasError() {
		t.Fatalf("the provider schema is not valid: %v", diags)
	}
	if resp.Schema.MarkdownDescription == "" {
		t.Error("the provider has no description")
	}
	sensitive := map[string]bool{"password": true, "token": true, "headers": true}
	for name, attribute := range resp.Schema.Attributes {
		if attribute.GetMarkdownDescription() == "" {
			t.Errorf("the provider attribute %q has no MarkdownDescription", name)
		}
		if !attribute.IsOptional() || attribute.IsRequired() {
			t.Errorf("the provider attribute %q must be optional: each can come from the environment or has a default", name)
		}
		if attribute.IsSensitive() != sensitive[name] {
			t.Errorf("the provider attribute %q: sensitive = %t, want %t", name, attribute.IsSensitive(), sensitive[name])
		}
	}
}

// TestHeadersDescriptionNamesWhatIsRefused: the validation and the docs
// both read the client's list, so a name added there shows up in both.
func TestHeadersDescriptionNamesWhatIsRefused(t *testing.T) {
	t.Parallel()
	description := providerSchema(t).Schema.Attributes["headers"].GetMarkdownDescription()
	reserved := client.ReservedHeaders()
	for _, name := range []string{"Authorization", "X-MLFLOW-WORKSPACE", "Accept", "Content-Type", "Content-Length", "Host"} {
		if !slices.Contains(reserved, name) {
			t.Errorf("the client no longer refuses %s as an extra header", name)
		}
	}
	for _, name := range reserved {
		if !strings.Contains(description, "`"+name+"`") {
			t.Errorf("the description of headers does not name `%s`, which is refused: %s", name, description)
		}
	}
	if !strings.Contains(description, "`User-Agent`") {
		t.Errorf("the description of headers does not say what happens to a User-Agent: %s", description)
	}
}

func TestEnvironmentVariablesBelongToAttributes(t *testing.T) {
	t.Parallel()
	attributes := providerSchema(t).Schema.Attributes
	seen := map[string]string{}
	for attribute, variable := range EnvironmentVariables() {
		if _, ok := attributes[attribute]; !ok {
			t.Errorf("%s is listed for %q, which is not a provider attribute", variable, attribute)
		}
		if !strings.HasPrefix(variable, "MLFLOW_") {
			t.Errorf("%s: the provider reads only the variables of MLflow's own client", variable)
		}
		if other, twice := seen[variable]; twice {
			t.Errorf("%s stands for both %q and %q", variable, other, attribute)
		}
		seen[variable] = attribute
	}
}

// TestEverySchema checks each data source and resource the provider
// registers: a valid schema, and a description on it and on every attribute,
// because the descriptions are the reference documentation. A write-only
// attribute of a resource is a secret, and is marked as sensitive.
func TestEverySchema(t *testing.T) {
	t.Parallel()
	mlflow := New("test")()
	names := map[string]bool{}
	check := func(kind, name, description string, attributes map[string]string) {
		// A data source and a resource may share a name; two of a kind may
		// not.
		if names[kind+" "+name] {
			t.Errorf("the %s %s is registered twice", kind, name)
		}
		names[kind+" "+name] = true
		if !strings.HasPrefix(name, "mlflow_") {
			t.Errorf("%s does not start with the provider's name", name)
		}
		if description == "" {
			t.Errorf("%s has no MarkdownDescription", name)
		}
		for attribute, text := range attributes {
			if text == "" {
				t.Errorf("%s: the attribute %q has no MarkdownDescription", name, attribute)
			}
		}
	}
	for _, factory := range mlflow.DataSources(t.Context()) {
		source := factory()
		var metadata datasource.MetadataResponse
		source.Metadata(t.Context(), datasource.MetadataRequest{ProviderTypeName: "mlflow"}, &metadata)
		var schema datasource.SchemaResponse
		source.Schema(t.Context(), datasource.SchemaRequest{}, &schema)
		if diags := schema.Schema.ValidateImplementation(t.Context()); diags.HasError() {
			t.Errorf("data source %s: the schema is not valid: %v", metadata.TypeName, diags)
		}
		descriptions := map[string]string{}
		for name, attribute := range schema.Schema.Attributes {
			descriptions[name] = attribute.GetMarkdownDescription()
		}
		check("data source", metadata.TypeName, schema.Schema.MarkdownDescription, descriptions)
	}
	writeOnly := 0
	for _, factory := range mlflow.Resources(t.Context()) {
		managed := factory()
		var metadata resource.MetadataResponse
		managed.Metadata(t.Context(), resource.MetadataRequest{ProviderTypeName: "mlflow"}, &metadata)
		var schema resource.SchemaResponse
		managed.Schema(t.Context(), resource.SchemaRequest{}, &schema)
		if diags := schema.Schema.ValidateImplementation(t.Context()); diags.HasError() {
			t.Errorf("resource %s: the schema is not valid: %v", metadata.TypeName, diags)
		}
		descriptions := map[string]string{}
		for name, attribute := range schema.Schema.Attributes {
			descriptions[name] = attribute.GetMarkdownDescription()
			// A value that is kept out of the plan and the state is one that
			// must not be printed either: without the mark, the CLI shows it
			// in the diff of the configuration and in every error about it.
			if attribute.IsWriteOnly() {
				writeOnly++
				if !attribute.IsSensitive() {
					t.Errorf("%s: the attribute %q is write-only and not sensitive", metadata.TypeName, name)
				}
			}
		}
		check("resource", metadata.TypeName, schema.Schema.MarkdownDescription, descriptions)
	}
	if writeOnly == 0 {
		t.Error("no resource has a write-only attribute; the check of their marks looks at nothing")
	}
	for _, registered := range []string{
		"data source mlflow_server", "data source mlflow_experiment", "resource mlflow_experiment",
		"data source mlflow_registered_model", "resource mlflow_registered_model", "resource mlflow_registered_model_alias",
		"resource mlflow_webhook", "resource mlflow_gateway_secret", "resource mlflow_gateway_model_definition",
		"resource mlflow_gateway_endpoint", "resource mlflow_gateway_budget_policy", "data source mlflow_gateway_endpoint",
		"data source mlflow_gateway_model_definition", "data source mlflow_gateway_secret", "resource mlflow_workspace",
		"resource mlflow_user", "resource mlflow_role", "resource mlflow_role_permission",
		"resource mlflow_role_assignment", "resource mlflow_user_permission", "data source mlflow_role",
		"data source mlflow_user", "data source mlflow_workspace", "data source mlflow_workspaces",
	} {
		if !names[registered] {
			t.Errorf("the %s is not registered", registered)
		}
	}
}

// protocol is the provider as Terraform talks to it, without Terraform.
type protocol struct {
	t      *testing.T
	server tfprotov6.ProviderServer
	schema *tfprotov6.GetProviderSchemaResponse
}

func newProtocol(t *testing.T) *protocol {
	t.Helper()
	server, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := server.GetProviderSchema(t.Context(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil || len(schema.Diagnostics) > 0 {
		t.Fatalf("GetProviderSchema: %v %v", err, schema.Diagnostics)
	}
	return &protocol{t: t, server: server, schema: schema}
}

// unknown stands for a value Terraform does not know yet.
type unknown struct{}

// object builds a value of the schema's type from Go values; attributes
// that are left out are null.
func (p *protocol) object(schema *tfprotov6.Schema, values map[string]any) *tfprotov6.DynamicValue {
	p.t.Helper()
	objectType := schema.ValueType().(tftypes.Object)
	attributes := map[string]tftypes.Value{}
	for name, attributeType := range objectType.AttributeTypes {
		attributes[name] = tftypes.NewValue(attributeType, nil)
	}
	for name, value := range values {
		attributeType, ok := objectType.AttributeTypes[name]
		if !ok {
			p.t.Fatalf("the schema has no attribute %q", name)
		}
		if holdsObjects(attributeType) {
			attributes[name] = nestedValue(p.t, attributeType, value)
			continue
		}
		switch typed := value.(type) {
		case unknown:
			attributes[name] = tftypes.NewValue(attributeType, tftypes.UnknownValue)
		case map[string]string:
			elements := map[string]tftypes.Value{}
			for key, element := range typed {
				elements[key] = tftypes.NewValue(tftypes.String, element)
			}
			attributes[name] = tftypes.NewValue(attributeType, elements)
		case map[string]any:
			// A map with elements that are null or not known: nil stands
			// for the one and unknown{} for the other.
			elements := map[string]tftypes.Value{}
			for key, element := range typed {
				if _, notKnown := element.(unknown); notKnown {
					element = tftypes.UnknownValue
				}
				elements[key] = tftypes.NewValue(tftypes.String, element)
			}
			attributes[name] = tftypes.NewValue(attributeType, elements)
		case events:
			attributes[name] = tftypes.NewValue(attributeType, typed.elements(attributeType.(tftypes.Set).ElementType))
		case []string:
			// A set of texts.
			elements := make([]tftypes.Value, len(typed))
			for i, element := range typed {
				elements[i] = tftypes.NewValue(tftypes.String, element)
			}
			attributes[name] = tftypes.NewValue(attributeType, elements)
		default:
			attributes[name] = tftypes.NewValue(attributeType, value)
		}
	}
	encoded, err := tfprotov6.NewDynamicValue(objectType, tftypes.NewValue(objectType, attributes))
	if err != nil {
		p.t.Fatal(err)
	}
	return &encoded
}

// schemaTypes reads the type of every resource and of every data source
// off its schema, as the framework has it. What the provider tells a CLI
// about a schema has one type for every number, so it does not tell a
// 32-bit float from a 64-bit one, nor either from an integer: the state of
// a provider that changed one into the other is read by the same CLI, and
// by another type of the code.
func schemaTypes(t *testing.T) (resources, dataSources map[string]attr.Type) {
	t.Helper()
	mlflow := New("test")()
	resources, dataSources = map[string]attr.Type{}, map[string]attr.Type{}
	for _, factory := range mlflow.Resources(t.Context()) {
		managed := factory()
		var metadata resource.MetadataResponse
		managed.Metadata(t.Context(), resource.MetadataRequest{ProviderTypeName: "mlflow"}, &metadata)
		var schema resource.SchemaResponse
		managed.Schema(t.Context(), resource.SchemaRequest{}, &schema)
		resources[metadata.TypeName] = schema.Schema.Type()
	}
	for _, factory := range mlflow.DataSources(t.Context()) {
		source := factory()
		var metadata datasource.MetadataResponse
		source.Metadata(t.Context(), datasource.MetadataRequest{ProviderTypeName: "mlflow"}, &metadata)
		var schema datasource.SchemaResponse
		source.Schema(t.Context(), datasource.SchemaRequest{}, &schema)
		dataSources[metadata.TypeName] = schema.Schema.Type()
	}
	return resources, dataSources
}

// membersOf returns the attributes of a type that holds objects, and how it
// holds them: an object itself, or a list, a set or a map of objects. A type
// that holds none has neither.
func membersOf(held attr.Type) (shape string, members map[string]attr.Type) {
	of := func(collection string, element attr.Type) (string, map[string]attr.Type) {
		if object, isObject := element.(attr.TypeWithAttributeTypes); isObject {
			return collection + " of objects", object.AttributeTypes()
		}
		return "", nil
	}
	switch typed := held.(type) {
	case attr.TypeWithAttributeTypes:
		return "object", typed.AttributeTypes()
	case basetypes.ListType:
		return of("list", typed.ElemType)
	case basetypes.SetType:
		return of("set", typed.ElemType)
	case basetypes.MapType:
		return of("map", typed.ElemType)
	default:
		return "", nil
	}
}

// agreement is what the comparison of two types found: the attributes that
// both have under one name, those that have another type in one than in the
// other, and those that only one of the two has. An attribute inside
// another one is named with a period, as models.weight.
type agreement struct {
	shared, differ, onlyFirst, onlySecond []string
}

// compare holds a type to another one, attribute for attribute, the
// members of an attribute that holds objects included. What only one of
// the two has is written down and not looked into. The types are those of
// the framework, of which a number has three: an integer of 64 bits and a
// float of 32 and of 64.
func (a *agreement) compare(path string, first, second attr.Type) {
	if path != "" {
		a.shared = append(a.shared, path)
	}
	firstShape, firstMembers := membersOf(first)
	secondShape, secondMembers := membersOf(second)
	if firstMembers == nil || secondMembers == nil {
		if !first.Equal(second) {
			a.differ = append(a.differ, fmt.Sprintf("%s: %s, and %s", path, first, second))
		}
		return
	}
	if firstShape != secondShape {
		a.differ = append(a.differ, fmt.Sprintf("%s: %s, and %s", path, firstShape, secondShape))
	}
	inside := func(name string) string {
		if path == "" {
			return name
		}
		return path + "." + name
	}
	for _, name := range slices.Sorted(maps.Keys(firstMembers)) {
		if other, both := secondMembers[name]; both {
			a.compare(inside(name), firstMembers[name], other)
		} else {
			a.onlyFirst = append(a.onlyFirst, inside(name))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(secondMembers)) {
		if _, both := firstMembers[name]; !both {
			a.onlySecond = append(a.onlySecond, inside(name))
		}
	}
}

// What a data source says of an object is what its resource says of it,
// and what a resource takes from another one is what that one gives: a
// configuration passes a value on, and no conversion stands between the
// two. The names and the types are read off the schemas of the framework
// (schemaTypes), so a number of another width is another type.
//
// Every type name that is both a data source and a resource is compared,
// with the members of the attributes that hold objects. What only one of
// the two has is listed here: an attribute that is renamed in one of them
// is then one that each has alone, and fails the test. The pairs below are
// what refers from one type to another: an id that an attribute of another
// resource takes, and the rows of a list that are objects with a resource
// of their own.
func TestDataSourcesAgreeWithTheirResources(t *testing.T) {
	resources, dataSources := schemaTypes(t)
	type alone struct{ dataSource, managed []string }
	both := map[string]alone{
		experimentType:        {dataSource: []string{"last_update_time"}, managed: []string{"force_destroy"}},
		gatewayEndpointType:   {},
		gatewayDefinitionType: {},
		gatewaySecretType:     {managed: []string{"secret_value_wo", "secret_value_wo_version"}},
		modelType: {
			dataSource: []string{"aliases", "last_updated_timestamp", "latest_version"}, managed: []string{"force_destroy"},
		},
		roleType:      {dataSource: []string{"permissions"}},
		userType:      {managed: []string{"password_wo", "password_wo_version"}},
		workspaceType: {managed: []string{"delete_mode"}},
	}
	for typeName, source := range dataSources {
		managed, isResource := resources[typeName]
		if !isResource {
			continue
		}
		expected, listed := both[typeName]
		if !listed {
			t.Errorf("%s is a data source and a resource, and the test does not say what only one of them has", typeName)
			continue
		}
		delete(both, typeName)
		var found agreement
		found.compare("", source, managed)
		if len(found.shared) == 0 {
			t.Errorf("%s: the data source and the resource have no attribute of the same name", typeName)
		}
		for _, difference := range found.differ {
			t.Errorf("%s: the data source and the resource have another type for %s", typeName, difference)
		}
		if !slices.Equal(found.onlyFirst, expected.dataSource) {
			t.Errorf("%s: only the data source has %v, want %v", typeName, found.onlyFirst, expected.dataSource)
		}
		if !slices.Equal(found.onlySecond, expected.managed) {
			t.Errorf("%s: only the resource has %v, want %v", typeName, found.onlySecond, expected.managed)
		}
	}
	for typeName := range both {
		t.Errorf("%s is not both a data source and a resource any more", typeName)
	}

	// at returns the type of an attribute of a schema, by its name, and of
	// a member of the objects it holds by the names with periods between.
	at := func(schemas map[string]attr.Type, typeName, path string) attr.Type {
		t.Helper()
		held, has := schemas[typeName]
		if !has {
			t.Fatalf("the provider has no %s among %v", typeName, slices.Sorted(maps.Keys(schemas)))
		}
		for name := range strings.SplitSeq(path, ".") {
			_, members := membersOf(held)
			member, has := members[name]
			if !has {
				t.Fatalf("%s has no attribute %s", typeName, path)
			}
			held = member
		}
		return held
	}

	// An attribute that takes the value of an attribute of another type, or
	// that the provider writes from the same value of the server.
	type attribute struct {
		schemas        map[string]attr.Type
		typeName, path string
	}
	for _, reference := range []struct{ takes, from attribute }{
		{attribute{resources, roleAssignmentType, "role_id"}, attribute{resources, roleType, "id"}},
		{attribute{resources, roleAssignmentType, "role_id"}, attribute{dataSources, roleDataType, "id"}},
		{attribute{resources, rolePermissionType, "role_id"}, attribute{resources, roleType, "id"}},
		{attribute{resources, rolePermissionType, "role_id"}, attribute{dataSources, roleDataType, "id"}},
		{attribute{resources, roleAssignmentType, "user_id"}, attribute{resources, userType, "id"}},
		{attribute{resources, roleAssignmentType, "user_id"}, attribute{dataSources, userDataType, "id"}},
		{attribute{resources, userPermissionType, "user_id"}, attribute{resources, userType, "id"}},
		{attribute{resources, userPermissionType, "user_id"}, attribute{dataSources, userDataType, "id"}},
		{attribute{resources, roleAssignmentType, "username"}, attribute{resources, userType, "username"}},
		{attribute{resources, userPermissionType, "username"}, attribute{resources, userType, "username"}},
		{attribute{resources, roleAssignmentType, "role_workspace"}, attribute{resources, roleType, "workspace"}},
		{attribute{resources, rolePermissionType, "role_workspace"}, attribute{resources, roleType, "workspace"}},
		{attribute{resources, roleType, "workspace"}, attribute{resources, workspaceType, "name"}},
		{attribute{resources, userPermissionType, "workspace"}, attribute{resources, workspaceType, "name"}},
		{attribute{resources, experimentType, "workspace"}, attribute{resources, workspaceType, "name"}},
		{attribute{resources, gatewayDefinitionType, "secret_id"}, attribute{resources, gatewaySecretType, "id"}},
		{attribute{resources, gatewayEndpointType, "models.model_definition_id"}, attribute{resources, gatewayDefinitionType, "id"}},
		{attribute{resources, gatewayEndpointType, "experiment_id"}, attribute{resources, experimentType, "id"}},
		{attribute{resources, budgetPolicyType, "target_value"}, attribute{resources, gatewayEndpointType, "id"}},
		{attribute{resources, aliasType, "name"}, attribute{resources, modelType, "name"}},
	} {
		takes := at(reference.takes.schemas, reference.takes.typeName, reference.takes.path)
		from := at(reference.from.schemas, reference.from.typeName, reference.from.path)
		if !takes.Equal(from) {
			t.Errorf("%s of %s is %s, and %s of %s, which it has the value of, is %s",
				reference.takes.path, reference.takes.typeName, takes, reference.from.path, reference.from.typeName, from)
		}
	}

	// The rows of a list of a data source, and what manages or reads one
	// such object: every attribute of a row is one of the other, with its
	// type. A permission of a single user is a permission of a role of the
	// server's own, and is listed as one.
	permissionRow := []string{"id", "permission", "resource_pattern", "resource_type"}
	workspaceRow := []string{"default_artifact_root", "description", "name"}
	for _, rows := range []struct {
		list    attribute
		other   attr.Type
		name    string
		members []string
	}{
		{attribute{dataSources, roleDataType, "permissions"}, resources[rolePermissionType], rolePermissionType, permissionRow},
		{attribute{dataSources, roleDataType, "permissions"}, resources[userPermissionType], userPermissionType, permissionRow},
		{attribute{dataSources, workspacesDataType, "workspaces"}, resources[workspaceType], workspaceType, workspaceRow},
		{attribute{dataSources, workspacesDataType, "workspaces"}, dataSources[workspaceDataType], "the data source " + workspaceDataType, workspaceRow},
	} {
		what := fmt.Sprintf("%s of %s, and %s", rows.list.path, rows.list.typeName, rows.name)
		list, isList := at(rows.list.schemas, rows.list.typeName, rows.list.path).(basetypes.ListType)
		if !isList {
			t.Errorf("%s: the rows are no list", what)
			continue
		}
		var found agreement
		found.compare("", list.ElemType, rows.other)
		for _, difference := range found.differ {
			t.Errorf("%s: another type for %s", what, difference)
		}
		if len(found.onlyFirst) > 0 {
			t.Errorf("%s: a row has %v, which the other does not have", what, found.onlyFirst)
		}
		if !slices.Equal(found.shared, rows.members) {
			t.Errorf("%s: a row and the other share %v, want %v", what, found.shared, rows.members)
		}
	}
}

// holdsObjects reports whether an attribute is an object or a list of
// objects.
func holdsObjects(attributeType tftypes.Type) bool {
	if list, isList := attributeType.(tftypes.List); isList {
		return list.ElementType.Is(tftypes.Object{})
	}
	return attributeType.Is(tftypes.Object{})
}

// nestedValue encodes an object, written as a map[string]any, or a list of
// objects, written as a []map[string]any. An attribute that a map leaves
// out is null. Anywhere in it nil stands for null and unknown{} for a
// value that is not known yet; a number is an int64 or a float64.
func nestedValue(t *testing.T, valueType tftypes.Type, value any) tftypes.Value {
	t.Helper()
	switch typed := value.(type) {
	case nil:
		return tftypes.NewValue(valueType, nil)
	case unknown:
		return tftypes.NewValue(valueType, tftypes.UnknownValue)
	case map[string]any:
		object, isObject := valueType.(tftypes.Object)
		if !isObject {
			t.Fatalf("%v is written as an object, and the schema has %s", value, valueType)
		}
		members := map[string]tftypes.Value{}
		for name, memberType := range object.AttributeTypes {
			members[name] = nestedValue(t, memberType, typed[name])
		}
		for name := range typed {
			if _, known := object.AttributeTypes[name]; !known {
				t.Fatalf("the schema has no nested attribute %q", name)
			}
		}
		return tftypes.NewValue(valueType, members)
	case []map[string]any:
		list, isList := valueType.(tftypes.List)
		if !isList {
			t.Fatalf("%v is written as a list, and the schema has %s", value, valueType)
		}
		elements := make([]tftypes.Value, len(typed))
		for i, element := range typed {
			// A nil map is a null element, not an object without members.
			if element == nil {
				elements[i] = tftypes.NewValue(list.ElementType, nil)
				continue
			}
			elements[i] = nestedValue(t, list.ElementType, element)
		}
		return tftypes.NewValue(valueType, elements)
	default:
		return tftypes.NewValue(valueType, value)
	}
}

func (p *protocol) validate(values map[string]any) []*tfprotov6.Diagnostic {
	p.t.Helper()
	resp, err := p.server.ValidateProviderConfig(p.t.Context(), &tfprotov6.ValidateProviderConfigRequest{
		Config: p.object(p.schema.Provider, values),
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return resp.Diagnostics
}

func (p *protocol) configure(values map[string]any) []*tfprotov6.Diagnostic {
	p.t.Helper()
	resp, err := p.server.ConfigureProvider(p.t.Context(), &tfprotov6.ConfigureProviderRequest{
		TerraformVersion: "1.17.1",
		Config:           p.object(p.schema.Provider, values),
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return resp.Diagnostics
}

// readServer reads the mlflow_server data source and returns its state as
// printable values; nil stands for null.
func (p *protocol) readServer() (map[string]any, []*tfprotov6.Diagnostic) {
	p.t.Helper()
	schema := p.schema.DataSourceSchemas["mlflow_server"]
	resp, err := p.server.ReadDataSource(p.t.Context(), &tfprotov6.ReadDataSourceRequest{
		TypeName: "mlflow_server",
		Config:   p.object(schema, nil),
	})
	if err != nil {
		p.t.Fatal(err)
	}
	if resp.State == nil {
		return nil, resp.Diagnostics
	}
	state, err := resp.State.Unmarshal(schema.ValueType())
	if err != nil {
		p.t.Fatal(err)
	}
	var attributes map[string]tftypes.Value
	if err := state.As(&attributes); err != nil {
		p.t.Fatal(err)
	}
	out := map[string]any{}
	for name, value := range attributes {
		out[name] = plain(p.t, value)
	}
	return out, resp.Diagnostics
}

func plain(t *testing.T, value tftypes.Value) any {
	t.Helper()
	if value.IsNull() {
		return nil
	}
	if value.Type().Is(tftypes.Bool) {
		var out bool
		if err := value.As(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	var out string
	if err := value.As(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// notInAWorkspace are the resources that name no workspace: a workspace
// itself and a user of the basic-auth app, which live in none, and a
// permission and an assignment of a role, which are in the workspace of
// their role and have the id of that role where another resource has its
// workspace. Their import ID has no workspace in front, and what holds
// every other resource to the conventions of the workspaces holds these to
// having none.
var notInAWorkspace = []string{
	"mlflow_workspace", "mlflow_user", "mlflow_role_permission", "mlflow_role_assignment",
}

// needTheAuthApp are the resources whose import with a workspace in front
// asks the server what it is, and exist only where the basic-auth app runs.
var needTheAuthApp = []string{roleType, "mlflow_user_permission"}

// importedWhole are those of notInAWorkspace whose import ID is a name that
// may hold any character, a slash included, and the attribute the name goes
// to. Such an id cannot be refused for a slash: a text with a workspace in
// front is the name of another object, and has to be taken as that, whole,
// with nothing of it read as a workspace.
var importedWhole = map[string]string{"mlflow_user": attrUsername}

// TestImportExamplesAreIDsTheResourcesTake: the import.sh of a resource is
// printed on its page, and a reader writes an own command after it. Each
// file has two commands, the first for a server without workspaces and the
// second with a workspace in front of the same id, and the ImportState of the
// resource has to take both. The file of a resource whose objects are in no
// workspace has one command, and its ImportState refuses the id with a
// workspace in front, or, where every text is a name, takes it whole as the
// name of another object.
func TestImportExamplesAreIDsTheResourcesTake(t *testing.T) {
	command := regexp.MustCompile(`(?m)^terraform import (\S+)\.\S+ (\S+)$`)
	const workspace = "team-a"
	for _, factory := range New("test")().Resources(t.Context()) {
		var metadata resource.MetadataResponse
		factory().Metadata(t.Context(), resource.MetadataRequest{ProviderTypeName: "mlflow"}, &metadata)
		typeName := metadata.TypeName
		t.Run(typeName, func(t *testing.T) {
			path := filepath.Join("..", "..", "examples", "resources", typeName, "import.sh")
			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			commands := command.FindAllStringSubmatch(string(content), -1)
			if slices.Contains(notInAWorkspace, typeName) {
				if len(commands) != 1 {
					t.Fatalf("%s has %d import commands, want one: the object is in no workspace: %q", path, len(commands), commands)
				}
				if commands[0][1] != typeName {
					t.Errorf("%s imports a %s", path, commands[0][1])
				}
				id := commands[0][2]
				mlflow := (&scripted{t: t, workspaces: true}).configured(nil)
				state, diagnostics := mlflow.importing(typeName, id)
				wantDiagnostics(t, diagnostics)
				if state == nil {
					t.Fatalf("%s: the import of %q returns no state", path, id)
				}
				if _, has := state[attrWorkspace]; has {
					t.Errorf("%s has a workspace attribute, and its objects are in no workspace", typeName)
				}
				prefixed := workspace + "/" + id
				state, diagnostics = mlflow.importing(typeName, prefixed)
				if named, whole := importedWhole[typeName]; whole {
					wantDiagnostics(t, diagnostics)
					if state == nil || state[named] != prefixed {
						t.Errorf("%s: the import of %q has the state %s, want all of the id as its %s", path, prefixed, state, named)
					}
					if _, has := state[attrWorkspace]; has {
						t.Errorf("%s: the import of %q made a workspace of a part of the id", path, prefixed)
					}
					return
				}
				if state != nil || !hasError(diagnostics) {
					t.Errorf("%s: the import of %q with a workspace in front is taken, with the state %s", path, id, state)
				}
				return
			}
			if len(commands) != 2 {
				t.Fatalf("%s has %d import commands, want one without a workspace and one with: %q", path, len(commands), commands)
			}
			if got, want := commands[1][2], workspace+"/"+commands[0][2]; got != want {
				t.Errorf("%s: the id with a workspace is %q, want %q", path, got, want)
			}
			for i, found := range commands {
				if found[1] != typeName {
					t.Errorf("%s imports a %s", path, found[1])
				}
				withWorkspaces := i == 1
				server := &scripted{t: t, workspaces: withWorkspaces, auth: slices.Contains(needTheAuthApp, typeName)}
				state, diagnostics := server.configured(nil).importing(typeName, found[2])
				wantDiagnostics(t, diagnostics)
				switch {
				case state == nil:
					t.Errorf("%s: the import of %q returns no state", path, found[2])
				case withWorkspaces && state[attrWorkspace] != workspace:
					t.Errorf("%s: the import of %q has the workspace %#v, want %q", path, found[2], state[attrWorkspace], workspace)
				}
			}
		})
	}
}

// TestImportIDsTakeTheDefaultWorkspaceWhereThereIsNoOther: a server without
// workspaces reports the workspace "default" for everything it holds, and
// the workspace attribute of every resource takes that name there. So does
// its import ID: with "default" in front, the import makes the state that
// the same ID makes without it, and any other workspace in front is the
// error it is for the attribute. The IDs are those of the import.sh of each
// resource.
//
// A permission of a single user is the one resource whose import writes the
// name to the state itself, because an ID with a pattern that has a slash
// needs a workspace in front on every server. Its read writes the same
// name for an ID without it, as the read of every resource does.
func TestImportIDsTakeTheDefaultWorkspaceWhereThereIsNoOther(t *testing.T) {
	command := regexp.MustCompile(`(?m)^terraform import (\S+)\.\S+ (\S+)$`)
	for _, factory := range New("test")().Resources(t.Context()) {
		var metadata resource.MetadataResponse
		factory().Metadata(t.Context(), resource.MetadataRequest{ProviderTypeName: "mlflow"}, &metadata)
		typeName := metadata.TypeName
		if slices.Contains(notInAWorkspace, typeName) {
			continue
		}
		t.Run(typeName, func(t *testing.T) {
			content, err := os.ReadFile(filepath.Join("..", "..", "examples", "resources", typeName, "import.sh"))
			if err != nil {
				t.Fatal(err)
			}
			commands := command.FindAllStringSubmatch(string(content), -1)
			if len(commands) == 0 {
				t.Fatalf("the import.sh of %s has no import command", typeName)
			}
			id := commands[0][2]
			importing := func(id string) (attributes, []*tfprotov6.Diagnostic) {
				server := &scripted{t: t, auth: slices.Contains(needTheAuthApp, typeName)}
				return server.configured(nil).importing(typeName, id)
			}
			alone, diagnostics := importing(id)
			wantDiagnostics(t, diagnostics)
			inDefault, diagnostics := importing(client.DefaultWorkspace + "/" + id)
			wantDiagnostics(t, diagnostics)
			if alone == nil || inDefault == nil {
				t.Fatalf("the import of %q returns the state %s, and with the default workspace in front %s", id, alone, inDefault)
			}
			want := maps.Clone(alone)
			if typeName == "mlflow_user_permission" {
				want[attrWorkspace] = client.DefaultWorkspace
			}
			if got := inDefault.String(); got != want.String() {
				t.Errorf("the import of %q with the default workspace in front makes the state\n  %s\nwant the state of the "+
					"import without it:\n  %s", id, got, want)
			}
			state, diagnostics := importing("team-a/" + id)
			if state != nil || !hasError(diagnostics) {
				t.Fatalf("the import of %q with another workspace in front is taken, with the state %s", id, state)
			}
			wantDiagnostics(t, diagnostics, withoutWorkspacesSummary, `names the workspace "team-a"`,
				fmt.Sprintf("%q", client.DefaultWorkspace))
		})
	}
}

func texts(diagnostics []*tfprotov6.Diagnostic) string {
	all := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		all = append(all, diagnostic.Summary+": "+diagnostic.Detail)
	}
	return strings.Join(all, "\n")
}

// TestValidateProviderConfig is what `terraform validate` runs: no
// environment, no server.
func TestValidateProviderConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		config  map[string]any
		wantErr string // empty: valid
	}{
		{name: "empty: everything may come from the environment", config: nil},
		{name: "address only", config: map[string]any{"tracking_uri": "https://mlflow.example.com/prefix/"}},
		{
			name: "everything", config: map[string]any{
				"tracking_uri": "http://127.0.0.1:5000", "username": "ada", "password": "correct-horse-battery",
				"workspace": "team-a", "headers": map[string]string{"X-Proxy-Key": "k"}, "ca_cert_file": "ca.pem",
				"client_cert_file": "c.pem", "client_key_file": "k.pem", "insecure_skip_verify": false,
				"request_timeout": "45s", "max_retries": 0,
			},
		},
		{
			name: "token and username", config: map[string]any{"token": "t", "username": "ada"},
			wantErr: "Conflicting credentials: token cannot be set together with username",
		},
		{
			name: "token and password", config: map[string]any{"token": "t", "password": "p"},
			wantErr: "Conflicting credentials: token cannot be set together with password",
		},
		{name: "a token alone", config: map[string]any{"token": "t"}},
		{name: "a token that is not known yet, and a user", config: map[string]any{"token": unknown{}, "username": "ada"}},
		{name: "a user that is not known yet, and a token", config: map[string]any{"token": "t", "username": unknown{}}},
		{name: "the user alone: the password may be in the environment", config: map[string]any{"username": "ada"}},
		{name: "everything unknown", config: map[string]any{
			"tracking_uri": unknown{}, "request_timeout": unknown{}, "max_retries": unknown{}, "headers": unknown{},
		}},
		{name: "no scheme", config: map[string]any{"tracking_uri": "mlflow.example.com"}, wantErr: "Invalid tracking URI"},
		{name: "another scheme", config: map[string]any{"tracking_uri": "databricks://prod"}, wantErr: "Invalid tracking URI"},
		{name: "a file store", config: map[string]any{"tracking_uri": "./mlruns"}, wantErr: "Invalid tracking URI"},
		{name: "no host", config: map[string]any{"tracking_uri": "https://"}, wantErr: "Invalid tracking URI"},
		{
			name: "credentials in the address", config: map[string]any{"tracking_uri": "https://ada:pw@mlflow.example.com"},
			wantErr: "Credentials belong in username and password",
		},
		{name: "a query", config: map[string]any{"tracking_uri": "https://mlflow.example.com/?x=1"}, wantErr: "Invalid tracking URI"},
		{
			// What the address bar of a browser shows on MLflow's pages.
			name: "a fragment", config: map[string]any{"tracking_uri": "https://mlflow.example.com/#/experiments"},
			wantErr: "Invalid tracking URI",
		},
		{name: "an empty address", config: map[string]any{"tracking_uri": ""}, wantErr: "Invalid tracking URI"},
		{name: "an empty user", config: map[string]any{"username": "", "password": "p"}, wantErr: "username"},
		{name: "a timeout that is no duration", config: map[string]any{"request_timeout": "soon"}, wantErr: "Invalid duration"},
		{name: "a timeout without a unit", config: map[string]any{"request_timeout": "30"}, wantErr: "Invalid duration"},
		{name: "a timeout of zero", config: map[string]any{"request_timeout": "0s"}, wantErr: "Invalid duration"},
		{name: "a negative timeout", config: map[string]any{"request_timeout": "-5s"}, wantErr: "Invalid duration"},
		{name: "negative retries", config: map[string]any{"max_retries": -1}, wantErr: "max_retries"},
		{name: "too many retries", config: map[string]any{"max_retries": 11}, wantErr: "max_retries"},
		{name: "the most retries", config: map[string]any{"max_retries": 10}},
		{
			name: "Authorization as an extra header", config: map[string]any{"headers": map[string]string{"authorization": "x"}},
			wantErr: "headers",
		},
		{
			name:    "the workspace as an extra header",
			config:  map[string]any{"headers": map[string]string{"X-Mlflow-Workspace": "x"}},
			wantErr: "headers",
		},
		{name: "a header without a name", config: map[string]any{"headers": map[string]string{"": "x"}}, wantErr: "headers"},
		{
			name:   "a User-Agent and a cookie as extra headers",
			config: map[string]any{"headers": map[string]string{"User-Agent": "mine", "Cookie": "a=b"}},
		},
	}
	// Every header the client refuses is refused here first, in any case,
	// where `terraform validate` finds it.
	for _, reserved := range client.ReservedHeaders() {
		for _, name := range []string{reserved, strings.ToLower(reserved), strings.ToUpper(reserved)} {
			tests = append(tests, struct {
				name    string
				config  map[string]any
				wantErr string
			}{
				name: name + " as an extra header", config: map[string]any{"headers": map[string]string{name: "x"}},
				wantErr: "headers",
			})
		}
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := texts(newProtocol(t).validate(tc.config))
			if tc.wantErr == "" {
				if got != "" {
					t.Fatalf("the configuration is refused: %s", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantErr) {
				t.Fatalf("diagnostics = %q, want one with %q", got, tc.wantErr)
			}
		})
	}
}

// clearEnvironment removes what the developer's shell may hold for MLflow.
func clearEnvironment(t *testing.T) {
	t.Helper()
	for _, variable := range EnvironmentVariables() {
		t.Setenv(variable, "")
	}
}

// standIn is an MLflow server reduced to the three answers that identify
// it.
type standIn struct {
	version string
	// serverInfo is the body of server-info; a file store without
	// workspaces when empty.
	serverInfo string
	// currentUser is the body of users/current. Empty means that the route
	// does not exist, as on a server without the auth app.
	currentUser string

	requests atomic.Int64
	mu       sync.Mutex
	agents   []string
}

// start serves the stand-in and returns its address.
func (s *standIn) start(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests.Add(1)
		s.mu.Lock()
		s.agents = append(s.agents, r.UserAgent())
		s.mu.Unlock()
		switch {
		case r.URL.Path == "/version":
			_, _ = fmt.Fprint(w, s.version)
		case r.URL.Path == "/api/3.0/mlflow/server-info":
			_, _ = fmt.Fprint(w, cmp.Or(s.serverInfo, `{"store_type":"FileStore","workspaces_enabled":false}`))
		case r.URL.Path == "/api/2.0/mlflow/users/current" && s.currentUser != "":
			_, _ = fmt.Fprint(w, s.currentUser)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// userAgents returns the User-Agent of every request so far.
func (s *standIn) userAgents() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.agents)
}

func TestConfigureMakesNoRequest(t *testing.T) {
	clearEnvironment(t)
	server := &standIn{version: "3.18.1"}
	address := server.start(t)
	mlflow := newProtocol(t)

	if diagnostics := mlflow.configure(map[string]any{"tracking_uri": address}); len(diagnostics) > 0 {
		t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
	}
	if got := server.requests.Load(); got != 0 {
		t.Fatalf("configuring the provider sent %d requests; the server must be asked on first use only", got)
	}

	state, diagnostics := mlflow.readServer()
	if len(diagnostics) > 0 {
		t.Fatalf("ReadDataSource: %s", texts(diagnostics))
	}
	want := map[string]any{
		"version": "3.18.1", "store_type": "FileStore", "workspaces_enabled": false, "gateway_enabled": false,
		"auth_enabled": false, "current_user": nil, "is_admin": false,
	}
	if fmt.Sprint(state) != fmt.Sprint(want) {
		t.Errorf("state =\n  %v\nwant\n  %v", state, want)
	}
	if got := server.requests.Load(); got != 3 {
		t.Errorf("the first read sent %d requests, want the 3 that identify the server", got)
	}
	// The version the provider was built as, which newProtocol sets to
	// "test", is what the operator of the server sees in its logs.
	for _, agent := range server.userAgents() {
		if agent != "terraform-provider-mlflow/test" {
			t.Errorf("a request went out as %q, want terraform-provider-mlflow/test", agent)
		}
	}
	if _, diagnostics := mlflow.readServer(); len(diagnostics) > 0 {
		t.Fatalf("second ReadDataSource: %s", texts(diagnostics))
	}
	if got := server.requests.Load(); got != 3 {
		t.Errorf("a second read asked the server again: %d requests", got)
	}
}

// TestServerDataSourceMapsEveryAttribute reads the data source from
// stand-ins that differ in every attribute, and compares the whole state.
// On the plain stand-in of the other tests the four booleans are all false
// and the user is null, so any attribute could be fed from the field of
// another without a difference.
func TestServerDataSourceMapsEveryAttribute(t *testing.T) {
	clearEnvironment(t)
	tests := []struct {
		name   string
		server *standIn
		want   map[string]any
	}{
		{
			name: "a database with workspaces and the gateway switched off",
			server: &standIn{
				version:    "3.18.1",
				serverInfo: `{"store_type":"SqlStore","workspaces_enabled":true,"features_enabled":{"gateway":false}}`,
			},
			want: map[string]any{
				"version": "3.18.1", "store_type": "SqlStore", "workspaces_enabled": true, "gateway_enabled": false,
				"auth_enabled": false, "current_user": nil, "is_admin": false,
			},
		},
		{
			name: "a database with the gateway and nothing else",
			server: &standIn{
				version:    "3.15.2",
				serverInfo: `{"store_type":"SqlStore","workspaces_enabled":false}`,
			},
			want: map[string]any{
				"version": "3.15.2", "store_type": "SqlStore", "workspaces_enabled": false, "gateway_enabled": true,
				"auth_enabled": false, "current_user": nil, "is_admin": false,
			},
		},
		{
			name: "the auth app, a user who is not an administrator",
			server: &standIn{
				version:     "3.18.1",
				currentUser: `{"is_basic_auth":true,"user":{"id":2,"is_admin":false,"username":"ada"}}`,
			},
			want: map[string]any{
				"version": "3.18.1", "store_type": "FileStore", "workspaces_enabled": false, "gateway_enabled": false,
				"auth_enabled": true, "current_user": "ada", "is_admin": false,
			},
		},
		{
			name: "the auth app, an administrator",
			server: &standIn{
				version:     "3.14.0",
				currentUser: `{"is_basic_auth":true,"user":{"id":1,"is_admin":true,"username":"admin"}}`,
			},
			want: map[string]any{
				"version": "3.14.0", "store_type": "FileStore", "workspaces_enabled": false, "gateway_enabled": false,
				"auth_enabled": true, "current_user": "admin", "is_admin": true,
			},
		},
		{
			name:   "a server that reports no store and no version",
			server: &standIn{version: "unknown", serverInfo: `{"workspaces_enabled":false}`},
			want: map[string]any{
				"version": nil, "store_type": nil, "workspaces_enabled": false, "gateway_enabled": false,
				"auth_enabled": false, "current_user": nil, "is_admin": false,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mlflow := newProtocol(t)
			if diagnostics := mlflow.configure(map[string]any{"tracking_uri": tc.server.start(t)}); len(diagnostics) > 0 {
				t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
			}
			state, diagnostics := mlflow.readServer()
			if len(diagnostics) > 0 {
				t.Fatalf("ReadDataSource: %s", texts(diagnostics))
			}
			// fmt prints a map in the order of its keys, and nil for null,
			// which an empty string must not pass for.
			if got, want := fmt.Sprintf("%#v", state), fmt.Sprintf("%#v", tc.want); got != want {
				t.Errorf("state =\n  %s\nwant\n  %s", got, want)
			}
		})
	}
}

func TestServerDataSourceWithoutAVersion(t *testing.T) {
	clearEnvironment(t)
	server := &standIn{version: "who knows"}
	mlflow := newProtocol(t)
	if diagnostics := mlflow.configure(map[string]any{"tracking_uri": server.start(t)}); len(diagnostics) > 0 {
		t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
	}
	state, diagnostics := mlflow.readServer()
	if len(diagnostics) > 0 {
		t.Fatalf("ReadDataSource: %s", texts(diagnostics))
	}
	if version, present := state["version"]; !present || version != nil {
		t.Errorf("version = %v, want null for a server that does not tell", version)
	}
}

func TestServerDataSourceErrors(t *testing.T) {
	clearEnvironment(t)
	t.Run("a server that is too old", func(t *testing.T) {
		address := (&standIn{version: "3.13.0"}).start(t)
		mlflow := newProtocol(t)
		if diagnostics := mlflow.configure(map[string]any{"tracking_uri": address}); len(diagnostics) > 0 {
			t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
		}
		_, diagnostics := mlflow.readServer()
		want := "Cannot identify the MLflow server: the server at " + address +
			" runs MLflow 3.13.0, which is older than 3.14.0, the oldest release this provider is tested against"
		if got := texts(diagnostics); got != want {
			t.Errorf("diagnostics = %q, want %q", got, want)
		}
	})
	t.Run("a provider that was configured with values not known yet", func(t *testing.T) {
		mlflow := newProtocol(t)
		diagnostics := mlflow.configure(map[string]any{"tracking_uri": unknown{}, "password": unknown{}, "username": "ada"})
		if len(diagnostics) > 0 {
			t.Fatalf("ConfigureProvider must accept unknown values: %s", texts(diagnostics))
		}
		_, diagnostics = mlflow.readServer()
		got := texts(diagnostics)
		for _, want := range []string{"Provider configuration not known yet", "tracking_uri, password", "known only after apply"} {
			if !strings.Contains(got, want) {
				t.Errorf("diagnostics = %q, want them to contain %q", got, want)
			}
		}
	})
	t.Run("a data source that is read before the provider is configured", func(t *testing.T) {
		_, diagnostics := newProtocol(t).readServer()
		if got := texts(diagnostics); !strings.Contains(got, "Provider not configured") {
			t.Errorf("diagnostics = %q", got)
		}
	})
}

func TestConfigureProviderErrors(t *testing.T) {
	clearEnvironment(t)
	// What the environment of a shell set up for the mlflow command may
	// hold in MLFLOW_TRACKING_URI. No diagnostic may print it.
	const secret = "s3cr3t"
	tests := []struct {
		name    string
		config  map[string]any
		env     map[string]string
		wantErr string
	}{
		{name: "no address anywhere", wantErr: "Missing tracking URI: Set tracking_uri in the provider block or the MLFLOW_TRACKING_URI"},
		{
			name: "an address from the environment that is none", env: map[string]string{"MLFLOW_TRACKING_URI": "sqlite:///mlflow.db"},
			wantErr: `Invalid provider configuration: the tracking URI must start with http:// or https://, and this one starts with "sqlite:"`,
		},
		{
			name:    "a database with its password in the environment",
			env:     map[string]string{"MLFLOW_TRACKING_URI": "postgresql://mlflow:s3cr3t-db-pass@db:5432/mlflow"},
			wantErr: `Invalid provider configuration: the tracking URI must start with http:// or https://, and this one starts with "postgresql:"`,
		},
		{
			name:    "an address from the environment that cannot be parsed",
			env:     map[string]string{"MLFLOW_TRACKING_URI": "http://user:s3cr3t%ZZ@host"},
			wantErr: "Invalid provider configuration: the tracking URI is not a URL",
		},
		{
			name:    "the password where the port belongs",
			env:     map[string]string{"MLFLOW_TRACKING_URI": "http://user:s3cr3t"},
			wantErr: "Invalid provider configuration: the tracking URI is not a URL",
		},
		{
			name:    "credentials and no host in the environment",
			env:     map[string]string{"MLFLOW_TRACKING_URI": "http://user:s3cr3t@"},
			wantErr: "Invalid provider configuration: the tracking URI names no host",
		},
		{
			name:    "credentials in the address of the environment",
			env:     map[string]string{"MLFLOW_TRACKING_URI": "https://user:s3cr3t@mlflow.example.com"},
			wantErr: "Invalid provider configuration: the tracking URI must not contain credentials",
		},
		{
			name:    "a token in the query of the address of the environment",
			env:     map[string]string{"MLFLOW_TRACKING_URI": "https://mlflow.example.com/?token=s3cr3t"},
			wantErr: "Invalid provider configuration: the tracking URI must not have a query or a fragment",
		},
		{
			name:    "credentials in the address of the provider block",
			config:  map[string]any{"tracking_uri": "postgresql://mlflow:s3cr3t@db:5432/mlflow"},
			wantErr: "Invalid provider configuration: the tracking URI must start with http:// or https://",
		},
		{
			name: "a user without a password", config: map[string]any{"tracking_uri": "http://h", "username": "ada"},
			wantErr: "Incomplete credentials: username and password must be set together, and password is missing. " +
				"Set it in the provider block or with the MLFLOW_TRACKING_PASSWORD environment variable.",
		},
		{
			name: "a password without a user", config: map[string]any{"tracking_uri": "http://h"},
			env:     map[string]string{"MLFLOW_TRACKING_PASSWORD": "p"},
			wantErr: "Incomplete credentials: username and password must be set together, and username is missing.",
		},
		{
			name: "a client key without a certificate", config: map[string]any{"tracking_uri": "https://h", "client_key_file": "k.pem"},
			wantErr: "Invalid provider configuration: a client key file needs a client certificate file",
		},
		{
			name: "a CA file that does not exist", config: map[string]any{"tracking_uri": "https://h", "ca_cert_file": "/no/such/ca.pem"},
			wantErr: "Invalid provider configuration: read the CA certificate file",
		},
		{
			name: "the TLS switch of the environment misspelt", config: map[string]any{"tracking_uri": "https://h"},
			env:     map[string]string{"MLFLOW_TRACKING_INSECURE_TLS": "yes"},
			wantErr: `Invalid environment variable: MLFLOW_TRACKING_INSECURE_TLS must be true or false, got "yes".`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for name, value := range tc.env {
				t.Setenv(name, value)
			}
			got := texts(newProtocol(t).configure(tc.config))
			if !strings.Contains(got, tc.wantErr) {
				t.Errorf("diagnostics = %q\nwant one with %q", got, tc.wantErr)
			}
			if strings.Contains(got, secret) {
				t.Errorf("the diagnostics print the secret of the tracking URI: %q", got)
			}
		})
	}
}

func TestProviderMetadata(t *testing.T) {
	t.Parallel()
	var resp provider.MetadataResponse
	New("1.2.3")().Metadata(context.Background(), provider.MetadataRequest{}, &resp)
	if resp.TypeName != "mlflow" || resp.Version != "1.2.3" {
		t.Errorf("Metadata() = %+v", resp)
	}
}

func TestEnvironmentVariables(t *testing.T) {
	t.Parallel()
	// Not an order the code depends on; it pins the list, so that adding a
	// variable is a decision that shows up in a test.
	want := []string{
		"MLFLOW_TRACKING_CLIENT_CERT_PATH", "MLFLOW_TRACKING_INSECURE_TLS", "MLFLOW_TRACKING_PASSWORD",
		"MLFLOW_TRACKING_SERVER_CERT_PATH", "MLFLOW_TRACKING_TOKEN", "MLFLOW_TRACKING_URI",
		"MLFLOW_TRACKING_USERNAME", "MLFLOW_WORKSPACE",
	}
	got := slices.Sorted(maps.Values(EnvironmentVariables()))
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("environment variables = %v, want %v", got, want)
	}
}
