package meta

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	frameworkprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/provider"
)

func registered(t *testing.T) (dataSources, resources []string) {
	t.Helper()
	mlflow := provider.New("test")()
	for _, factory := range mlflow.DataSources(t.Context()) {
		var metadata datasource.MetadataResponse
		factory().Metadata(t.Context(), datasource.MetadataRequest{ProviderTypeName: "mlflow"}, &metadata)
		dataSources = append(dataSources, metadata.TypeName)
	}
	for _, factory := range mlflow.Resources(t.Context()) {
		var metadata resource.MetadataResponse
		factory().Metadata(t.Context(), resource.MetadataRequest{ProviderTypeName: "mlflow"}, &metadata)
		resources = append(resources, metadata.TypeName)
	}
	if len(dataSources)+len(resources) == 0 {
		t.Fatal("the provider registers nothing")
	}
	return dataSources, resources
}

// TestEveryResourceHasExamplesAndImport: the docs of a data source or
// resource without an example are a list of attributes, and a resource
// without an import example hides that it can be imported.
func TestEveryResourceHasExamplesAndImport(t *testing.T) {
	t.Parallel()
	dataSources, resources := registered(t)
	requireExample := func(path, declaration string) {
		if !exists(path) {
			t.Errorf("%s is missing", path)
			return
		}
		if !strings.Contains(read(t, path), declaration) {
			t.Errorf("%s does not contain %s", path, declaration)
		}
	}
	for _, name := range dataSources {
		requireExample("examples/data-sources/"+name+"/data-source.tf", `data "`+name+`"`)
		if page := "docs/data-sources/" + strings.TrimPrefix(name, "mlflow_") + ".md"; !exists(page) {
			t.Errorf("%s is missing; run `make docs`", page)
		}
	}
	for _, name := range resources {
		requireExample("examples/resources/"+name+"/resource.tf", `resource "`+name+`"`)
		requireExample("examples/resources/"+name+"/import.sh", "terraform import "+name+".")
		if page := "docs/resources/" + strings.TrimPrefix(name, "mlflow_") + ".md"; !exists(page) {
			t.Errorf("%s is missing; run `make docs`", page)
		}
	}
	// And the other way round: no example for something that is gone.
	for _, kind := range []struct {
		dir   string
		names []string
	}{{"examples/data-sources", dataSources}, {"examples/resources", resources}} {
		if !exists(kind.dir) {
			continue
		}
		for _, path := range glob(t, kind.dir+"/*") {
			if name := filepath.Base(path); !slices.Contains(kind.names, name) {
				t.Errorf("%s is an example for %q, which the provider does not register", path, name)
			}
		}
	}
}

var (
	// An endpoint of a configuration, from its first line to the brace that
	// closes it.
	endpointBlock = regexp.MustCompile(`(?ms)^resource "mlflow_gateway_endpoint" "(\w+)" \{$.*?^\}$`)
	// The line of such a block that switches usage tracking on.
	trackedUsage = regexp.MustCompile(`(?m)^  usage_tracking\s+= true$`)
)

// TestBudgetsOfThePagesCountSomething: the server counts what the calls of
// an endpoint cost only when the endpoint has usage tracking, which is off
// unless a configuration switches it on. A configuration of a page that has
// a budget policy says what the policy does, so its endpoints have usage
// tracking: copied without it, the policy would limit nothing, and no plan
// would say so.
func TestBudgetsOfThePagesCountSomething(t *testing.T) {
	t.Parallel()
	pages := slices.Concat([]string{"README.md"}, walk(t, "examples"), walk(t, "templates"))
	checked := 0
	for _, page := range pages {
		text := read(t, page)
		if !strings.Contains(text, `resource "mlflow_gateway_budget_policy"`) {
			continue
		}
		for _, block := range endpointBlock.FindAllStringSubmatch(text, -1) {
			checked++
			if !trackedUsage.MatchString(block[0]) {
				t.Errorf("%s has a budget policy and the endpoint %q without `usage_tracking = true`: the server counts "+
					"nothing of what the calls of that endpoint cost", page, block[1])
			}
		}
	}
	if checked == 0 {
		t.Fatal("no page has a budget policy beside an endpoint; the test reads the pages wrong")
	}
}

// TestStoreTypeSaysWhatNeedsADatabase: the description of `store_type` of
// the mlflow_server data source tells a user what a server on a directory
// cannot have. It names each group of objects whose row of the capability
// table asks for a database, and no other.
func TestStoreTypeSaysWhatNeedsADatabase(t *testing.T) {
	t.Parallel()
	var description string
	for line := range strings.SplitSeq(read(t, "docs/data-sources/server.md"), "\n") {
		if strings.HasPrefix(line, "- `store_type` ") {
			description = line
		}
	}
	if description == "" {
		t.Fatal("docs/data-sources/server.md does not describe store_type; run `make docs`")
	}
	for feature, name := range map[capability.Feature]string{
		capability.Tracking: "Experiments", capability.Registry: "Registered models", capability.Webhooks: "webhooks",
		capability.Gateway: "the AI Gateway",
	} {
		row, found := capability.Lookup(feature)
		if !found {
			t.Fatalf("the capability table has no row for %s", feature)
		}
		if named := strings.Contains(description, name); named != row.SQLStore {
			t.Errorf("the description of store_type names %q: %t, and its row of the capability table needs a database: %t\n%s",
				name, named, row.SQLStore, description)
		}
	}
}

// TestEveryOperationAsksWhatTheServerIs: every operation of a data source
// or resource starts at `providerData.server`, which identifies the server
// and checks it against the row of the capability table that the operation
// names. An operation that took the client directly would send its request
// to a server that cannot answer it, and the user would get MLflow's error
// instead of the sentence that names the requirement. The mlflow_server
// data source is the exception: it reports what any server is.
func TestEveryOperationAsksWhatTheServerIs(t *testing.T) {
	t.Parallel()
	dataSources, resources := registered(t)
	check := func(file string, operations ...string) {
		if !exists(file) {
			t.Errorf("%s is missing; a data source or resource lives in a file named after it", file)
			return
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, read(t, file), 0)
		if err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for _, declaration := range parsed.Decls {
			method, ok := declaration.(*ast.FuncDecl)
			if !ok || method.Recv == nil || !slices.Contains(operations, method.Name.Name) {
				continue
			}
			found[method.Name.Name] = true
			asks := false
			ast.Inspect(method.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				selector, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || selector.Sel.Name != "server" || len(call.Args) != 2 {
					return true
				}
				if feature, ok := call.Args[1].(*ast.SelectorExpr); ok {
					if pkg, ok := feature.X.(*ast.Ident); ok && pkg.Name == "capability" {
						asks = true
					}
				}
				return true
			})
			if !asks {
				t.Errorf("%s: %s does not call server(ctx, capability.<Feature>)", file, method.Name.Name)
			}
		}
		for _, operation := range operations {
			if !found[operation] {
				t.Errorf("%s has no method %s", file, operation)
			}
		}
	}
	for _, name := range dataSources {
		if name != "mlflow_server" {
			check("internal/provider/"+strings.TrimPrefix(name, "mlflow_")+"_data_source.go", "Read")
		}
	}
	for _, name := range resources {
		check("internal/provider/"+strings.TrimPrefix(name, "mlflow_")+"_resource.go", "Create", "Read", "Update", "Delete")
	}
}

var (
	// The source of a provider in a required_providers block.
	sourceLine = regexp.MustCompile(`(?m)^\s*source\s*=\s*"([^"]*)"`)
	// The address of a provider in a registry, wherever it is written out,
	// or that of its page there.
	registryAddress = regexp.MustCompile(`registry\.(?:terraform\.io|opentofu\.org)/(?:providers/)?[\w.-]+/[\w.-]+`)
)

// TestProviderAddressIsTheSameEverywhere: the address is one constant, which
// the plugin server announces. The examples, the README and the docs tell
// users what to write in required_providers; with another address there,
// `terraform init` finds nothing or finds somebody else's provider.
func TestProviderAddressIsTheSameEverywhere(t *testing.T) {
	t.Parallel()
	parts := strings.Split(provider.Address, "/")
	if len(parts) != 3 || parts[0] != "registry.terraform.io" {
		t.Fatalf("provider.Address = %q, want registry.terraform.io/<namespace>/<type>", provider.Address)
	}
	namespace, typeName := parts[1], parts[2]
	source := namespace + "/" + typeName

	var metadata frameworkprovider.MetadataResponse
	provider.New("test")().Metadata(t.Context(), frameworkprovider.MetadataRequest{}, &metadata)
	if metadata.TypeName != typeName {
		t.Errorf("the provider calls itself %q and its address ends in %q", metadata.TypeName, typeName)
	}
	// The registries find a provider by the name of its repository.
	if module := "module github.com/" + namespace + "/terraform-provider-" + typeName + "\n"; !strings.HasPrefix(read(t, "go.mod"), module) {
		t.Errorf("go.mod does not start with %q, the repository the address %s belongs to", module, provider.Address)
	}
	main := read(t, "main.go")
	if !strings.Contains(main, "Address: provider.Address,") {
		t.Error("main.go does not serve the provider under provider.Address")
	}

	// Where a user is told what to write: each of these has to say it.
	sources := map[string]int{"examples/provider/provider.tf": 0, "README.md": 0, "docs/index.md": 0}
	files := slices.Concat(
		[]string{"main.go", "README.md", "AGENTS.md", "CHANGELOG.md"}, walk(t, "examples"), walk(t, "docs"), walk(t, "templates"),
	)
	for _, path := range files {
		content := read(t, path)
		for _, match := range sourceLine.FindAllStringSubmatch(content, -1) {
			if _, counted := sources[path]; counted {
				sources[path]++
			}
			if match[1] != source {
				t.Errorf("%s:%d has the provider source %q, want %q", path, lineOf(content, match[0]), match[1], source)
			}
		}
		for _, written := range registryAddress.FindAllString(content, -1) {
			_, rest, _ := strings.Cut(written, "/")
			rest = strings.TrimPrefix(rest, "providers/")
			if rest != source {
				t.Errorf("%s:%d names the address %q; the provider is %s", path, lineOf(content, written), written, provider.Address)
			}
		}
	}
	for path, found := range sources {
		if found == 0 {
			t.Errorf("%s has no `source = %q`; it is where users copy the required_providers block from", path, source)
		}
	}
	if !strings.Contains(read(t, "AGENTS.md"), provider.Address) {
		t.Errorf("AGENTS.md does not name the address %s", provider.Address)
	}
}

// TestProviderDocsNameEveryAttributeAndEnvVar reads the published provider
// page. The attribute list in it is generated; that an attribute's
// description names its environment variable is written by hand.
func TestProviderDocsNameEveryAttributeAndEnvVar(t *testing.T) {
	t.Parallel()
	page := read(t, "docs/index.md")
	var schema frameworkprovider.SchemaResponse
	provider.New("test")().Schema(t.Context(), frameworkprovider.SchemaRequest{}, &schema)
	if len(schema.Schema.Attributes) == 0 {
		t.Fatal("the provider has no attributes")
	}
	entries := map[string]string{}
	for name := range schema.Schema.Attributes {
		entry := regexp.MustCompile("(?m)^- `" + regexp.QuoteMeta(name) + "` \\(.*$").FindString(page)
		if entry == "" {
			t.Errorf("docs/index.md has no entry for the provider attribute `%s`; run `make docs`", name)
		}
		entries[name] = entry
	}
	variables := provider.EnvironmentVariables()
	if len(variables) == 0 {
		t.Fatal("the provider lists no environment variables")
	}
	for attribute, variable := range variables {
		if !strings.Contains(entries[attribute], "`"+variable+"`") {
			t.Errorf("the docs entry of `%s` does not name its environment variable `%s`: "+
				"say so in the attribute's MarkdownDescription and run `make docs`", attribute, variable)
		}
	}
	// A variable named in the docs that the provider does not read would
	// send users looking for a setting that does nothing.
	for _, variable := range regexp.MustCompile(`MLFLOW_[A-Z_]+`).FindAllString(page, -1) {
		if !slices.Contains(slices.Collect(maps.Values(variables)), variable) {
			t.Errorf("docs/index.md names %s, which the provider does not read", variable)
		}
	}
}

// TestClientAndCapabilityStayFreeOfTheFramework: the client is also the
// second opinion of the acceptance tests and must not depend on the
// Terraform side it checks. The logging library is the exception.
func TestClientAndCapabilityStayFreeOfTheFramework(t *testing.T) {
	t.Parallel()
	checked := 0
	for _, pattern := range []string{"internal/client/*.go", "internal/capability/*.go", "internal/capability/guide/*.go"} {
		for _, path := range glob(t, pattern) {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, path), nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			checked++
			for _, spec := range file.Imports {
				imported, _ := strconv.Unquote(spec.Path.Value)
				if strings.HasPrefix(imported, "github.com/hashicorp/terraform-plugin-") &&
					!strings.HasPrefix(imported, "github.com/hashicorp/terraform-plugin-log/") {
					t.Errorf("%s imports %s; internal/client and internal/capability know nothing about Terraform", path, imported)
				}
				if strings.Contains(imported, "/internal/provider") || strings.Contains(imported, "/internal/acctest") {
					t.Errorf("%s imports %s, which is the wrong direction", path, imported)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no file was checked")
	}
}

// TestChangelogHasAnUnreleasedSection: every change adds its line there,
// and a release turns the section into the release notes. Only the commit of
// a release has nothing there: the section of that release follows at once.
func TestChangelogHasAnUnreleasedSection(t *testing.T) {
	t.Parallel()
	changelog := read(t, "CHANGELOG.md")
	sections := regexp.MustCompile(`(?m)^## (.+)$`).FindAllStringSubmatch(changelog, -1)
	if len(sections) == 0 || sections[0][1] != "Unreleased" {
		t.Fatalf("the first section of CHANGELOG.md must be `## Unreleased`, got %v", sections)
	}
	body := changelog[strings.Index(changelog, "## Unreleased")+len("## Unreleased"):]
	prepared := strings.HasPrefix(body, "\n\n## v")
	if next := strings.Index(body, "\n## "); next >= 0 {
		body = body[:next]
	}
	if !strings.Contains(body, "\n- ") && !prepared {
		t.Error("the Unreleased section lists nothing; a branch with changes says what changed")
	}
}

// TestReadmeAndChangelogNameEveryResource: the README says what the
// provider manages today, and the changelog what a release brings. A data
// source or resource that neither names is one that users do not learn of.
func TestReadmeAndChangelogNameEveryResource(t *testing.T) {
	t.Parallel()
	dataSources, resources := registered(t)
	for _, path := range []string{"README.md", "CHANGELOG.md"} {
		content := read(t, path)
		for _, name := range slices.Concat(dataSources, resources) {
			if !strings.Contains(content, "`"+name+"`") {
				t.Errorf("%s does not name `%s`, which the provider registers", path, name)
			}
		}
	}
	// A data source and a resource of one name are two things, and the
	// changelog has a line for each.
	changelog := read(t, "CHANGELOG.md")
	for kind, names := range map[string][]string{"Data source": dataSources, "Resource": resources} {
		for _, name := range names {
			if entry := "- " + kind + " `" + name + "`"; !strings.Contains(changelog, entry) {
				t.Errorf("CHANGELOG.md has no entry that starts with %q", entry)
			}
		}
	}
}

// TestOnlyTheReceiverIsCalledAsAModel: a call of an endpoint of the AI
// Gateway makes the server call a provider of models with the value of a
// secret, and the secrets of the tests name real providers. So a test calls
// an endpoint only where the one address its secrets name is the inbox of
// the test at the receiver of the test servers.
//
// That is what the text of a test says, and a test finds out where a call
// went only after the server made it. So such a test also names no provider
// but those of modelProviderHosts, whose own addresses lead nowhere from a
// test server: a secret that lost its address on the way, or a release that
// does not read it, then fails the test and reaches nobody.
func TestOnlyTheReceiverIsCalledAsAModel(t *testing.T) {
	t.Parallel()
	const call, inbox, address = "InvokeGatewayEndpoint", "acctest.NewInbox(", `"api_base": inbox.URL`
	// The two ways a test names the provider of a secret or of a model
	// definition: as an attribute, and as an argument of definitionBlock.
	named := []*regexp.Regexp{
		regexp.MustCompile(`llm_provider = "([^"]*)"`),
		regexp.MustCompile(`\.definitionBlock\([^()]*, "([^"]*)", "[^"]*"\)`),
	}
	var calling []string
	for _, file := range slices.Concat(glob(t, "internal/provider/*_test.go"), glob(t, "internal/acctest/*.go")) {
		source := read(t, file)
		files := token.NewFileSet()
		parsed, err := parser.ParseFile(files, file, source, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, declaration := range parsed.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Body == nil {
				continue
			}
			body := source[files.Position(function.Body.Pos()).Offset:files.Position(function.Body.End()).Offset]
			if !strings.Contains(body, "."+call+"(") {
				continue
			}
			calling = append(calling, function.Name.Name)
			if !strings.Contains(body, inbox) || strings.Count(body, "api_base") != 1 || !strings.Contains(body, address) {
				t.Errorf("%s: %s calls an endpoint, and its secrets do not name the inbox of the test, and nothing "+
					"else, as their api_base", file, function.Name.Name)
			}
			for _, pattern := range named {
				providers := pattern.FindAllStringSubmatch(body, -1)
				if len(providers) == 0 {
					t.Errorf("%s: %s calls an endpoint, and nothing in it matches %s: this test cannot tell which "+
						"providers of models it names", file, function.Name.Name, pattern)
				}
				for _, match := range providers {
					if _, nowhere := modelProviderHosts[match[1]]; !nowhere {
						t.Errorf("%s: %s calls an endpoint and names the provider %q, whose own address a test server "+
							"can reach: use one of modelProviderHosts, or add it there and to the extra_hosts of "+
							"test/server/compose.yaml", file, function.Name.Name, match[1])
					}
				}
			}
		}
	}
	if len(calling) == 0 {
		t.Errorf("no acceptance test calls %s: nothing shows that a server calls a model with the value of a secret", call)
	}
}
