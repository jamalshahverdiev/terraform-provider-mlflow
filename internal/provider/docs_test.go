package provider_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// The tests of this file take the configurations and the commands of the
// README and of the guides as they are printed there and run them as a
// user does, with the CLI itself. They use the fixed names of the pages, so
// they run one after another and beside no other test with such a name.

var fencedBlock = regexp.MustCompile("(?ms)^```(\\w+)\n(.*?)^```$")

// blocksOf returns the code blocks of a page that are in a language. A
// block in "terraform" is a whole configuration but for its variables; a
// fragment is written as "hcl", and the tests that run one take it with
// blockWith.
func blocksOf(t *testing.T, page, language string) []string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("../..", page))
	if err != nil {
		t.Fatal(err)
	}
	var blocks []string
	for _, match := range fencedBlock.FindAllStringSubmatch(string(content), -1) {
		if match[1] == language {
			blocks = append(blocks, match[2])
		}
	}
	if len(blocks) == 0 {
		t.Fatalf("%s has no block in %s", page, language)
	}
	return blocks
}

// blockWith returns the one block of a page that holds a text.
func blockWith(t *testing.T, page, language, text string) string {
	t.Helper()
	blocks := slices.DeleteFunc(blocksOf(t, page, language), func(block string) bool { return !strings.Contains(block, text) })
	if len(blocks) != 1 {
		t.Fatalf("%s has %d blocks in %s with %q, want one", page, len(blocks), language, text)
	}
	return blocks[0]
}

// blockOf returns the block of a configuration that starts with a line,
// from that line to the brace that closes it, as the page has it.
func blockOf(t *testing.T, configuration, start string) string {
	t.Helper()
	_, rest, found := strings.Cut(configuration, start+" {\n")
	body, _, closed := strings.Cut(rest, "\n}\n")
	if !found || !closed {
		t.Fatalf("there is no block %q in\n%s", start, configuration)
	}
	return start + " {\n" + body + "\n}"
}

// lacks fails the test when the output of a command holds one of the texts.
func lacks(t *testing.T, output, what string, unwanted ...string) {
	t.Helper()
	for _, text := range unwanted {
		if strings.Contains(output, text) {
			t.Errorf("%s says %q:\n%s", what, text, output)
		}
	}
}

// withTheResourceInBetween returns a configuration of the guide to access
// management with the lookup of the role as the fragment of the page has
// it: through a terraform_data resource. The lookup of the fragment has to
// be the lookup of the configuration with another reference and nothing
// else, or the page would show one thing and the test would run another.
func withTheResourceInBetween(t *testing.T, page, configuration string) string {
	t.Helper()
	const lookedUp = `data "mlflow_role" "manager"`
	between := blockWith(t, page, "hcl", `resource "terraform_data" "planning"`)
	lookup := blockOf(t, configuration, lookedUp)
	if want := blockOf(t, between, lookedUp); strings.ReplaceAll(want, "terraform_data.planning.output",
		"mlflow_workspace.planning.name") != lookup {
		t.Fatalf("the lookup of the fragment of %s is not the lookup of its configuration with another reference:\n%s\n%s",
			page, want, lookup)
	}
	return replaced(t, configuration, map[string]string{lookup: strings.TrimSpace(between)})
}

// replaced puts what is true in this test where a page has an example. A
// value that the page does not have fails the test: it would run something
// else than the page says.
func replaced(t *testing.T, text string, pairs map[string]string) string {
	t.Helper()
	for example, value := range pairs {
		if !strings.Contains(text, example) {
			t.Fatalf("there is no %q in\n%s", example, text)
		}
		text = strings.ReplaceAll(text, example, value)
	}
	return text
}

// prints fails the test unless the output of a command holds every text.
func prints(t *testing.T, output string, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if !acctest.ErrorPattern(text).MatchString(output) {
			t.Errorf("the output does not say %q:\n%s", text, output)
		}
	}
}

// plansNothing fails the test unless the plan is empty.
func plansNothing(t *testing.T, cli acctest.CLI) {
	t.Helper()
	// With this option a plan that is not empty has the exit status 2.
	cli.Run(t, "plan", "-no-color", "-detailed-exitcode")
}

// environmentOf is what a shell has in which the mlflow command works.
func environmentOf(target acctest.Target) []string {
	variables := []string{"MLFLOW_TRACKING_URI=" + target.URL}
	if target.Server.HasAuth() {
		variables = append(variables,
			"MLFLOW_TRACKING_USERNAME="+acctest.AdminUsername, "MLFLOW_TRACKING_PASSWORD="+acctest.AdminPassword)
	}
	return variables
}

// usedVariable is a variable a configuration refers to.
var usedVariable = regexp.MustCompile(`\bvar\.(\w+)`)

// TestAccDocs_everyConfigurationIsValid: a configuration that a user copies
// from any page is formatted and valid. Only the variables may be missing.
func TestAccDocs_everyConfigurationIsValid(t *testing.T) {
	acctest.Use(t, acctest.Plain)
	pages := []string{"README.md"}
	for _, pattern := range []string{"docs/*.md", "docs/*/*.md"} {
		found, err := filepath.Glob(filepath.Join("../..", pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, page := range found {
			pages = append(pages, strings.TrimPrefix(filepath.ToSlash(page), "../../"))
		}
	}
	cli := acctest.NewCLI(t, "")
	checked := 0
	for _, page := range pages {
		content, err := os.ReadFile(filepath.Join("../..", page))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), "```terraform\n") {
			continue
		}
		for _, configuration := range blocksOf(t, page, "terraform") {
			if strings.Contains(configuration, "import {") && !strings.Contains(configuration, "resource ") {
				// Its resources are written by the CLI, which the test of
				// the guide to importing shows.
				continue
			}
			checked++
			for _, match := range usedVariable.FindAllStringSubmatch(configuration, -1) {
				if declaration := fmt.Sprintf("variable %q {", match[1]); !strings.Contains(configuration, declaration) {
					configuration += fmt.Sprintf("\n%s\n  type = string\n}\n", declaration)
				}
			}
			cli.Write(t, configuration)
			t.Logf("%s, block %d", page, checked)
			cli.Run(t, "fmt", "-check", "-diff")
			cli.Run(t, "validate", "-no-color")
		}
	}
	if checked < 20 {
		t.Errorf("only %d configurations were found on %v", checked, pages)
	}
}

// TestAccDocs_readme: the first thing a new user does.
func TestAccDocs_readme(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	s := place{server: acctest.Auth}.open(t, target)
	const page = "README.md"
	cli := acctest.NewCLI(t, blockWith(t, page, "terraform", "required_providers")+"\n"+
		blockWith(t, page, "terraform", `provider "mlflow"`)).With(environmentOf(target)...)

	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"), "Resources: 2 added, 0 changed, 0 destroyed.")
	experiment, err := s.server().GetExperimentByName(t.Context(), "fraud-detection")
	if err != nil || experiment.Tags["team"] != "risk" {
		t.Errorf("the server has the experiment %+v, %v", experiment, err)
	}
	if model := s.modelNamed(t, "fraud-detection"); model.Description != "Scores card payments for fraud." {
		t.Errorf("the server has the registered model %+v", model)
	}
	plansNothing(t, cli)
	prints(t, cli.Run(t, "destroy", "-no-color", "-auto-approve"), "Resources: 2 destroyed.")
}

// TestAccDocs_index: the example of the first page of the documentation,
// with the address and the password of the test server.
func TestAccDocs_index(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	configuration := replaced(t, blockWith(t, "docs/index.md", "terraform", "required_providers"), map[string]string{
		"https://mlflow.example.com": target.URL,
		`"terraform"`:                fmt.Sprintf("%q", acctest.AdminUsername),
	})
	cli := acctest.NewCLI(t, configuration+"\ndata \"mlflow_server\" \"this\" {}\n\noutput \"user\" {\n"+
		"  value = data.mlflow_server.this.current_user\n}\n").With("TF_VAR_mlflow_password=" + acctest.AdminPassword)

	cli.Run(t, "apply", "-no-color", "-auto-approve")
	if got := strings.TrimSpace(cli.Run(t, "output", "-raw", "user")); got != acctest.AdminUsername {
		t.Errorf("the provider is the user %q, want %q", got, acctest.AdminUsername)
	}
	// The page says of an ephemeral variable that its value is in no state
	// and no saved plan. One that is only sensitive is in the plan.
	cli.Run(t, "plan", "-no-color", "-out=ephemeral.plan", "-refresh-only")
	if found := cli.FilesWith(t, acctest.AdminPassword); len(found) != 0 {
		t.Errorf("the password is in %v", found)
	}
	cli.Write(t, replaced(t, configuration, map[string]string{"  ephemeral = true\n": ""}))
	cli.Run(t, "plan", "-no-color", "-out=sensitive.plan")
	if found := cli.FilesWith(t, acctest.AdminPassword); !slices.ContainsFunc(found, func(file string) bool {
		return strings.HasPrefix(file, "sensitive.plan")
	}) {
		t.Errorf("the password is in %v, and the guide says that a saved plan holds it", found)
	}
}

// TestAccDocs_aiGateway: the one configuration of the guide to the AI
// Gateway, applied as it is printed. It has a policy for an endpoint, which
// the oldest tested release does not have: on its lane the plan says what
// the guide says. No model is called: the secret of the guide is for a real
// provider of models.
func TestAccDocs_aiGateway(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	const page = "docs/guides/ai-gateway.md"
	cli := acctest.NewCLI(t, blockWith(t, page, "terraform", `resource "mlflow_gateway_endpoint" "chat"`)).
		With(append(environmentOf(target), "TF_VAR_openai_api_key=an-api-key-of-the-guide")...)
	if has, refusal := s.hasScope(capability.GatewayBudgetEndpointScope); !has {
		prints(t, cli.Fails(t, "apply", "-no-color", "-auto-approve"), "The server does not have this target scope", refusal)
		if left := s.endpointsNamed(t, "chat"); len(left) > 0 {
			t.Errorf("the plan was refused, and the server holds the endpoint %+v", left)
		}
		return
	}

	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"), "Resources: 6 added, 0 changed, 0 destroyed.")
	plansNothing(t, cli)
	endpoint := s.theEndpoint(t, "chat")
	usage, err := s.server().GetExperimentByName(t.Context(), "chat-usage")
	do(t, "read the experiment of the guide", err)
	if len(endpoint.Models) != 3 || !endpoint.Uses(s.theDefinition(t, "gpt-4o-mini").ID) || !endpoint.Uses(s.theDefinition(t, "gpt-4o").ID) ||
		!endpoint.UsageTracking || endpoint.ExperimentID != usage.ID || endpoint.Fallback.Strategy != client.GatewaySequential {
		t.Errorf("the server has the endpoint %+v, want the one of the guide, with its calls traced to the experiment %s", endpoint, usage.ID)
	}
	// The amount of the guide is no name: the policy is known by the
	// endpoint it is for, whose id no other policy of the server has.
	ofTheGuide := func() []client.BudgetPolicy {
		t.Helper()
		return slices.DeleteFunc(s.policiesWith(t, "50"), func(policy client.BudgetPolicy) bool {
			return policy.TargetValue != endpoint.ID
		})
	}
	if policies := ofTheGuide(); len(policies) != 1 || policies[0].Action != client.BudgetReject {
		t.Errorf("the server has the budget policies %+v, want the one of the guide for the endpoint %s", policies, endpoint.ID)
	}
	// What the guide says the provider keeps the server from making.
	if _, err := s.server().GetExperimentByName(t.Context(), "gateway/chat"); !client.IsNotFound(err) {
		t.Errorf("the server made an experiment of its own for the endpoint, or could not say: %v", err)
	}
	prints(t, cli.Run(t, "destroy", "-no-color", "-auto-approve"), "Resources: 6 destroyed.")
	if left := len(s.endpointsNamed(t, "chat")) + len(s.definitionsNamed(t, "gpt-4o")) + len(s.secretsNamed(t, "openai")) +
		len(ofTheGuide()); left > 0 {
		t.Errorf("the destroy left %d objects of the gateway on the server", left)
	}
}

const importingGuide = "docs/guides/importing.md"

// TestAccDocs_importing follows the guide: import blocks, the generated
// configuration, the apply, and then the same objects with the commands.
func TestAccDocs_importing(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	experiment := s.create(t, "fraud-detection")
	s.modelWithVersions(t, "fraud-detection", 1)
	do(t, "set the alias", s.server().SetRegisteredModelAlias(t.Context(), "fraud-detection", "champion", 1))
	webhook := s.createWebhook(t, client.WebhookSettings{
		Name: "deployments", URL: "https://ci.example.com/hooks/mlflow", Status: client.WebhookActive,
		Events: []client.WebhookEvent{{Entity: "MODEL_VERSION", Action: "CREATED"}},
	}, "a-secret-of-somebody-else")
	const webhookID = "3f2b8c1e-5d47-4a9b-8e06-9c1d2f7a4b35"
	theirs, ours := map[string]string{"api_key": acctest.RandomName("theirs")}, map[string]string{"api_key": acctest.RandomName("ours")}
	secret := s.createSecret(t, s.server(), client.GatewaySecretSettings{Name: "openai", Provider: "openai"}, theirs)
	definition := s.createDefinition(t, s.server(), client.GatewayModelDefinitionSettings{
		Name: "gpt-4o-mini", SecretID: secret.ID, Provider: "openai", ModelName: "gpt-4o-mini",
	})
	endpoint := s.createEndpoint(t, s.server(), "chat", definition.ID)
	policy, err := s.server().CreateBudgetPolicy(t.Context(), client.BudgetPolicySettings{
		Unit: client.BudgetUSD, Amount: 1000, Duration: client.BudgetDuration{Unit: "MONTHS", Value: 1},
		TargetScope: client.BudgetGlobal, Action: client.BudgetAlert,
	})
	do(t, "create the budget policy", err)
	t.Cleanup(func() {
		if err := s.server().DeleteBudgetPolicy(context.WithoutCancel(t.Context()), policy.ID); err != nil && !client.IsNotFound(err) {
			t.Errorf("delete the budget policy %q: %v", policy.ID, err)
		}
	})
	const secretID, definitionID = "s-3f2b8c1e5d474a9b8e069c1d2f7a4b35", "d-3f2b8c1e5d474a9b8e069c1d2f7a4b35"
	const endpointID, policyID = "e-3f2b8c1e5d474a9b8e069c1d2f7a4b35", "bp-3f2b8c1e5d474a9b8e069c1d2f7a4b35"
	holds := func(value map[string]string) {
		t.Helper()
		if got := s.theSecret(t, "openai"); got.ID != secret.ID || fmt.Sprint(got.MaskedValues) != fmt.Sprint(masks(value)) {
			t.Errorf("the server has the gateway secret %+v, want %s with what it shows of %v", got, secret.ID, masks(value))
		}
	}

	blocks := replaced(t, blockWith(t, importingGuide, "terraform", "to = mlflow_webhook.deployments"), map[string]string{
		`"12"`: fmt.Sprintf("%q", experiment), webhookID: webhook.ID, secretID: secret.ID, definitionID: definition.ID,
		endpointID: endpoint.ID, policyID: policy.ID,
	})
	cli := acctest.NewCLI(t, blocks).With(environmentOf(target)...)
	generate := strings.Fields(blockWith(t, importingGuide, "shell", "-generate-config-out"))[1:]
	// The value of a gateway secret is in no answer of the server: the
	// command says that it is required, and writes the file all the same.
	prints(t, cli.Fails(t, append(generate, "-no-color")...), "Missing Configuration for Required Attribute",
		"Must set a configuration value for the secret_value_wo attribute")

	// The reference that the guide recommends in place of the name.
	generated := filepath.Join(cli.Dir, "generated.tf")
	content, err := os.ReadFile(generated)
	if err != nil {
		t.Fatal(err)
	}
	// Only in the block of the alias: the CLI writes the resources in another
	// order each time, and an experiment after the alias that named the model
	// would depend on it, and be destroyed with it.
	t.Logf("generated.tf:\n%s", content)
	const header = `resource "mlflow_registered_model_alias" "champion"`
	before, rest, found := strings.Cut(string(content), header)
	if !found {
		t.Fatalf("no alias was generated:\n%s", content)
	}
	alias, after, found := strings.Cut(rest, "\n}\n")
	if !found {
		t.Fatalf("the block of the alias does not end:\n%s", rest)
	}
	alias = regexp.MustCompile(`(?m)^  name( +)= "fraud-detection"$`).
		ReplaceAllString(alias, "  name$1= mlflow_registered_model.fraud.name")
	if strings.Count(alias, "mlflow_registered_model.fraud.name") != 1 {
		t.Fatalf("the generated alias does not name its model once:\n%s", alias)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(cli.Dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The value and its number, and the reference in the place of the id.
	// These attributes are in one block each, wherever the CLI wrote it.
	edited := before + header + alias + "\n}\n" + after
	for pattern, value := range map[string]string{
		`(?m)^  secret_value_wo( +)= null.*$`:                 "  secret_value_wo$1= " + strings.TrimPrefix(written("", ours), " = "),
		`(?m)^  secret_value_wo_version( +)= null$`:           "  secret_value_wo_version$1= 1",
		`(?m)^  secret_id( +)= "s-[0-9a-f]{32}"$`:             "  secret_id$1= mlflow_gateway_secret.openai.id",
		`(?m)^( +)model_definition_id( +)= "d-[0-9a-f]{32}"$`: "${1}model_definition_id$2= mlflow_gateway_model_definition.gpt_4o_mini.id",
	} {
		line := regexp.MustCompile(pattern)
		if found := len(line.FindAllString(edited, -1)); found != 1 {
			t.Fatalf("the generated configuration has %d lines like %s, want one:\n%s", found, pattern, edited)
		}
		edited = line.ReplaceAllString(edited, value)
	}
	write("generated.tf", edited)
	// Until the apply the secret has the value it had. The apply sends the
	// one of the configuration, as the guide says.
	prints(t, cli.Run(t, "plan", "-no-color"), "8 to import, 0 to add, 1 to change, 0 to destroy.", "secret_value_wo_version")
	holds(theirs)
	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"), "8 imported, 0 added, 1 changed, 0 destroyed.")
	holds(ours)
	cli.Write(t, "")
	plansNothing(t, cli)

	// The pages of the model and the alias: a destroy that is refused for the
	// versions of the model has taken the alias, and an apply puts it back.
	prints(t, cli.Fails(t, "destroy", "-no-color", "-auto-approve", "-target=mlflow_registered_model.fraud"),
		"The registered model has versions", "The registered model was not changed.")
	if model := s.modelNamed(t, "fraud-detection"); model.LatestVersion != 1 || len(model.Aliases) != 0 {
		t.Errorf("a destroy that was refused left the registered model %+v, want it with its version and no alias", model)
	}
	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"), "Resources: 1 added, 0 changed, 0 destroyed.")
	if model := s.modelNamed(t, "fraud-detection"); model.Aliases["champion"] != 1 {
		t.Errorf("the apply did not put the alias back: %+v", model)
	}
	// The destroy of the model was for the model and its alias alone.
	if got := s.experimentWithID(t, experiment); got.Name != "fraud-detection" || got.LifecycleStage != client.StageActive {
		t.Errorf("the destroy of the registered model reached the experiment: %+v", got)
	}

	commands := replaced(t, blockWith(t, importingGuide, "shell", "terraform import mlflow_webhook"), map[string]string{
		"fraud 12\n": "fraud " + experiment + "\n", webhookID: webhook.ID, secretID: secret.ID, definitionID: definition.ID,
		endpointID: endpoint.ID, policyID: policy.ID,
	})
	for command := range strings.Lines(commands) {
		arguments := strings.Fields(command)[1:]
		cli.Run(t, "state", "rm", arguments[1])
		cli.Run(t, arguments...)
	}
	// Nothing but the number of the gateway secret, which no import knows.
	prints(t, cli.Run(t, "plan", "-no-color"), "0 to add, 1 to change, 0 to destroy.", "secret_value_wo_version")
	cli.Run(t, "apply", "-no-color", "-auto-approve")
	plansNothing(t, cli)

	// The experiment by its name, in a directory of its own.
	byName := replaced(t, blockWith(t, importingGuide, "terraform", "data.mlflow_experiment"), map[string]string{
		"churn-model": "fraud-detection",
	})
	named := acctest.NewCLI(t, byName).With(environmentOf(target)...)
	prints(t, named.Run(t, "plan", "-no-color"), "1 to import, 0 to add, 0 to change, 0 to destroy.")
	// What the guide says of a tag that the configuration leaves out.
	do(t, "set a tag", s.server().SetExperimentTag(t.Context(), experiment, "team", "risk"))
	prints(t, named.Run(t, "plan", "-no-color"), `- "team" = "risk"`, "1 to import, 0 to add, 1 to change, 0 to destroy.")
}

// TestAccDocs_importingFromAWorkspace: on a server with workspaces the
// command that generates the configuration fails and writes the file, and
// without the line that the guide names the file is good.
func TestAccDocs_importingFromAWorkspace(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	s := place{server: acctest.AuthWS, ownWorkspace: true}.open(t, target)
	experiment := s.create(t, "fraud-detection")
	cli := acctest.NewCLI(t, fmt.Sprintf("import {\n  to = mlflow_experiment.fraud\n  id = %q\n}\n", s.importID(experiment))).
		With(environmentOf(target)...)

	prints(t, cli.Fails(t, "plan", "-no-color", "-generate-config-out=generated.tf"), "The server chooses the artifact location")
	generated := filepath.Join(cli.Dir, "generated.tf")
	content, err := os.ReadFile(generated)
	if err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`(?m)^ +artifact_location += .*\n`)
	if err := os.WriteFile(generated, line.ReplaceAll(content, nil), 0o600); err != nil {
		t.Fatal(err)
	}
	prints(t, cli.Run(t, "plan", "-no-color"), "1 to import, 0 to add, 0 to change, 0 to destroy.")
}

// TestAccDocs_experimentBack follows the guide to soft delete: a destroy
// that is refused, the switch, the destroy, and the way back with the runs.
func TestAccDocs_experimentBack(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	const page = "docs/guides/experiments-and-soft-delete.md"
	configuration := blockWith(t, page, "terraform", `to = mlflow_experiment.fraud`)
	_, resource, found := strings.Cut(configuration, "}\n\n")
	if !found {
		t.Fatalf("no resource after the import block in\n%s", configuration)
	}
	cli := acctest.NewCLI(t, resource).With(environmentOf(target)...)
	cli.Run(t, "apply", "-no-color", "-auto-approve")
	first, err := s.server().GetExperimentByName(t.Context(), "fraud-detection")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.server().CreateRun(t.Context(), first.ID)
	do(t, "create a run", err)

	prints(t, cli.Fails(t, "destroy", "-no-color", "-auto-approve"), "The experiment holds data")
	allowed := replaced(t, resource, map[string]string{"\n}\n": "\n\n  force_destroy = true\n}\n"})
	cli.Write(t, allowed)
	// The switch counts as it is in the state, not as it is written.
	prints(t, cli.Fails(t, "destroy", "-no-color", "-auto-approve"), "The experiment holds data")
	cli.Run(t, "apply", "-no-color", "-auto-approve")
	cli.Run(t, "destroy", "-no-color", "-auto-approve")
	deleted := s.experimentWithID(t, first.ID)
	if deleted.Name != "fraud-detection-deleted-"+first.ID || deleted.LifecycleStage != client.StageDeleted {
		t.Fatalf("the destroy left %+v", deleted)
	}

	cli.Write(t, replaced(t, configuration, map[string]string{`"12"`: fmt.Sprintf("%q", first.ID)}))
	prints(t, cli.Run(t, "plan", "-no-color"), "1 to import, 0 to add, 1 to change, 0 to destroy.",
		`"deleted" -> "active"`, `"fraud-detection-deleted-`+first.ID+`" -> "fraud-detection"`)
	cli.Run(t, "apply", "-no-color", "-auto-approve")
	back := s.experimentWithID(t, first.ID)
	if hasRuns, err := s.server().ExperimentHasRuns(t.Context(), first.ID); err != nil || !hasRuns ||
		back.Name != "fraud-detection" || back.LifecycleStage != client.StageActive {
		t.Errorf("the experiment came back as %+v, with runs: %t, %v", back, hasRuns, err)
	}
	plansNothing(t, cli)
	cli.Write(t, allowed)
	cli.Run(t, "apply", "-no-color", "-auto-approve")
	cli.Run(t, "destroy", "-no-color", "-auto-approve")
}

// TestAccDocs_secret applies the pattern of the guide with a saved plan, as
// a pipeline does.
func TestAccDocs_secret(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	secret := acctest.RandomName("secret")
	configuration := blockWith(t, "docs/guides/secrets.md", "terraform", "secret_wo_version = 1")
	cli := acctest.NewCLI(t, configuration).With(environmentOf(target)...)
	given := cli.With("TF_VAR_deployments_secret=" + secret)

	given.Run(t, "plan", "-no-color", "-out=saved.plan")
	prints(t, cli.Fails(t, "apply", "-no-color", "saved.plan"), "No value for required variable")
	prints(t, given.Run(t, "apply", "-no-color", "saved.plan"), "1 added, 0 changed, 0 destroyed.")
	if hooks := s.webhooksNamed(t, "deployments"); len(hooks) != 1 {
		t.Errorf("the server has the webhooks %+v, want one", hooks)
	}
	if found := cli.FilesWith(t, secret); len(found) != 0 {
		t.Errorf("the secret is in %v", found)
	}
	if found := cli.FilesWith(t, "https://ci.example.com/hooks/mlflow"); !slices.Contains(found, "terraform.tfstate") {
		t.Errorf("the address of the webhook is in %v, and the guide says that it is in the state", found)
	}
	// A new value without a new number is not sent, and no plan says so.
	plansNothing(t, cli.With("TF_VAR_deployments_secret=another-"+secret))
	given.Run(t, "destroy", "-no-color", "-auto-approve")
}

// TestAccDocs_gatewaySecret applies the pattern of the guide for a gateway
// secret with a saved plan, and then does what the guide says of an import:
// the plan after it has one change, and the apply sends the value of the
// configuration.
func TestAccDocs_gatewaySecret(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	first, second := acctest.RandomName("key"), acctest.RandomName("key")
	configuration := blockWith(t, "docs/guides/secrets.md", "terraform", "secret_value_wo_version = 1")
	cli := acctest.NewCLI(t, configuration).With(environmentOf(target)...)
	given, changed := cli.With("TF_VAR_openai_api_key="+first), cli.With("TF_VAR_openai_api_key="+second)
	shows := func(value string) {
		t.Helper()
		if got, want := s.theSecret(t, "openai").MaskedValues, masks(map[string]string{"api_key": value}); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("the server shows %v of the value, want %v", got, want)
		}
	}

	given.Run(t, "plan", "-no-color", "-out=saved.plan")
	prints(t, given.Run(t, "apply", "-no-color", "saved.plan"), "1 added, 0 changed, 0 destroyed.")
	shows(first)
	for _, text := range []string{first, masked(first)} {
		if found := cli.FilesWith(t, text); len(found) != 0 {
			t.Errorf("%q of the value is in %v", text, found)
		}
	}
	if found := cli.FilesWith(t, `"api_key"`); !slices.Contains(found, "terraform.tfstate") {
		t.Errorf("the name of the key is in %v, and the guide says that it is in the state", found)
	}
	// A new value without a new number is not sent, and no plan says so.
	plansNothing(t, changed)
	shows(first)

	// After an import the state has no number, and the first apply sends the
	// value of the configuration, which is another one by now.
	id := s.theSecret(t, "openai").ID
	changed.Run(t, "state", "rm", "mlflow_gateway_secret.openai")
	changed.Run(t, "import", "-no-color", "mlflow_gateway_secret.openai", id)
	prints(t, changed.Run(t, "plan", "-no-color"), "secret_value_wo_version", "0 to add, 1 to change, 0 to destroy.")
	shows(first)
	changed.Run(t, "apply", "-no-color", "-auto-approve")
	shows(second)
	if got := s.theSecret(t, "openai").ID; got != id {
		t.Errorf("the secret is %s after the import and the apply, want the one that was imported, %s", got, id)
	}
	changed.Run(t, "destroy", "-no-color", "-auto-approve")
}

// TestAccDocs_workspaces: the one configuration of the guide to workspaces,
// applied as it is printed: a workspace, and in it two experiments, a
// registered model, a webhook and the four objects of the AI Gateway. Then
// an alias, which needs a version that the test makes. One destroy removes
// it all, in the order the CLI chooses, and the workspace last although the
// two experiments are then deleted and not gone: they are what the test
// removes from the default workspace afterwards, with `mlflow gc`, which is
// why it runs beside no other test. The webhook has the name of the page in
// every run: the destroy gives it a name of its own before it deletes it,
// so the deleted webhook that the server keeps, and moves to the default
// workspace, is in the way of no later run on the same servers. No model is
// called.
func TestAccDocs_workspaces(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	s := place{server: acctest.AuthWS}.open(t, target)
	const page = "docs/guides/workspaces.md"
	name, versioned := s.workspaceName(t), acctest.RandomName("model")
	const hook = "deployments"
	inside := s.admin.InWorkspace(name)
	configuration := replaced(t, blockWith(t, page, "terraform", `resource "mlflow_workspace" "team_a"`), map[string]string{
		`"team-a"`: fmt.Sprintf("%q", name),
		// The server calls the webhook when the alias is set.
		"https://ci.example.com/hooks/mlflow": acctest.NewInbox(t).URL,
	})
	if !strings.Contains(configuration, fmt.Sprintf("%q", hook)) {
		t.Fatalf("the configuration of %s names no webhook %q", page, hook)
	}
	withModel := configuration + block("mlflow_registered_model", "versioned", fmt.Sprintf("name = %q", versioned),
		"workspace = mlflow_workspace.team_a.name", "force_destroy = true")
	withAlias := withModel + block("mlflow_registered_model_alias", "champion", "name = mlflow_registered_model.versioned.name",
		`alias = "champion"`, "version = 1", "workspace = mlflow_workspace.team_a.name")
	cli := acctest.NewCLI(t, withModel).
		With(append(environmentOf(target), "TF_VAR_openai_api_key=an-api-key-of-the-guide")...)

	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"), "Resources: 10 added, 0 changed, 0 destroyed.")
	_, err := inside.CreateModelVersion(t.Context(), versioned, "s3://tfacc-bucket/model")
	do(t, "create a version of the registered model", err)
	cli.Write(t, withAlias)
	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"), "Resources: 1 added, 0 changed, 0 destroyed.")
	plansNothing(t, cli)

	if got := s.theWorkspace(t, name).Description; got != "Models and experiments of team A." {
		t.Errorf("the workspace of the guide has the description %q", got)
	}
	fraud, err := inside.GetExperimentByName(t.Context(), "fraud-detection")
	do(t, "read the experiment of the guide", err)
	usage, err := inside.GetExperimentByName(t.Context(), "chat-usage")
	do(t, "read the experiment of the endpoint", err)
	content := map[string]int{}
	count := func(what string, number int, err error) {
		do(t, "list the "+what+" of the workspace", err)
		content[what] = number
	}
	models, err := inside.SearchRegisteredModels(t.Context(), false)
	count("registered models", len(models), err)
	webhooks, err := inside.ListWebhooks(t.Context())
	count("webhooks", len(webhooks), err)
	secrets, err := inside.ListGatewaySecrets(t.Context())
	count("gateway secrets", len(secrets), err)
	definitions, err := inside.ListGatewayModelDefinitions(t.Context(), "")
	count("model definitions", len(definitions), err)
	endpoints, err := inside.ListGatewayEndpoints(t.Context())
	count("endpoints", len(endpoints), err)
	policies, err := inside.ListBudgetPolicies(t.Context())
	count("budget policies", len(policies), err)
	want := map[string]int{
		"registered models": 2, "webhooks": 1, "gateway secrets": 1, "model definitions": 1, "endpoints": 1, "budget policies": 1,
	}
	if fmt.Sprint(content) != fmt.Sprint(want) {
		t.Errorf("the workspace of the guide holds %v, want %v", content, want)
	}
	if len(endpoints) == 1 && (!endpoints[0].UsageTracking || endpoints[0].ExperimentID != usage.ID) {
		t.Errorf("the endpoint of the guide is %+v, want its calls traced to the experiment %s", endpoints[0], usage.ID)
	}
	withVersion, err := inside.GetRegisteredModel(t.Context(), versioned)
	do(t, "read the registered model with the alias", err)
	if got := withVersion.Aliases["champion"]; got != 1 {
		t.Errorf("the alias champion points to the version %d, want 1", got)
	}

	destroyed := cli.Run(t, "destroy", "-no-color", "-auto-approve")
	prints(t, destroyed, "Resources: 11 destroyed.", "What destroys left in the workspace was moved to the default workspace",
		fmt.Sprintf("The provider found nothing in the workspace %q but 2 experiments that a destroy left deleted and "+
			"that hold nothing", name),
		"Whatever else this server keeps in a workspace was moved as well.")
	if _, err := s.admin.GetWorkspace(t.Context(), name); !client.IsNotFound(err) {
		t.Errorf("the workspace of the guide after the destroy: %v, want it gone", err)
	}
	// What the page says the destroy leaves: the two experiments, deleted,
	// in the default workspace, under names that nothing else wants.
	for _, experiment := range []client.Experiment{fraud, usage} {
		moved, err := s.admin.GetExperiment(t.Context(), experiment.ID)
		if err != nil || moved.Workspace != client.DefaultWorkspace || moved.LifecycleStage != client.StageDeleted ||
			moved.Name != experiment.Name+"-deleted-"+experiment.ID {
			t.Errorf("the experiment %s (%q) after the destroy of its workspace: %+v, %v", experiment.ID, experiment.Name, moved, err)
		}
	}
	// Nothing else went to the default workspace: what the workspace held
	// besides was destroyed before it.
	for _, name := range []string{"fraud-detection", versioned} {
		if _, err := s.admin.GetRegisteredModel(t.Context(), name); !client.IsNotFound(err) {
			t.Errorf("the registered model %q in the default workspace: %v, want none", name, err)
		}
	}
	if left := len(s.secretsNamed(t, "openai")) + len(s.endpointsNamed(t, "chat")) + len(s.webhooksNamed(t, hook)); left > 0 {
		t.Errorf("the destroy left %d objects of the guide in the default workspace", left)
	}
	s.removeForGood(t, fraud.ID, usage.ID)
}

// TestAccDocs_accessManagement: the one configuration of the guide to access
// management, applied as it is printed, with the values of the page: a
// workspace, the role of the team with its permissions, three users, the
// role of the team for each, the role that the server made for the managers
// of the workspace for the lead, an experiment, and for one user a
// permission of its own on it. The first plan says what the guide says of
// the lookup of that role. What the server then holds is asked through the
// second client, and what it lets is tried as three of the users. Two plans
// hold what the guide says of a later change: another description of the
// workspace and a new password for one member are two updates and no
// replacement, and with the lookup that refers to the workspace itself the
// same description replaces the assignment of the lead. The import
// blocks that the guide to importing has for these resources plan nothing
// but imports. One destroy removes all of it; the experiment is then deleted
// in the default workspace, where the test removes it with `mlflow gc`,
// which is why it runs beside no other test.
func TestAccDocs_accessManagement(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	s := place{server: acctest.AuthWS}.open(t, target)
	const page = "docs/guides/access-management.md"
	const workspace, teamRole, baseline = "demand-planning", "planners", "demand-baseline"
	const lead, editor, member = "amara", "jonas", "mei"
	s.workspace = workspace
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := acctest.RemoveWorkspace(cleanup, s.admin, workspace); err != nil {
			t.Errorf("delete the workspace %q: %v", workspace, err)
		}
	})
	passwords := map[string]string{}
	for _, username := range []string{lead, editor, member} {
		s.deletedAfterwards(t, username)
		passwords[username] = acctest.RandomName("password")
	}
	configuration := blockWith(t, page, "terraform", `resource "mlflow_workspace" "planning"`)
	values := blockWith(t, page, "hcl", "baseline_editor")
	for _, named := range []string{lead + " = { lead = true }", editor + " = {}", member + "   = {}", fmt.Sprintf("baseline_editor = %q", editor)} {
		if !strings.Contains(values, named) {
			t.Fatalf("the values of %s have no %q:\n%s", page, named, values)
		}
	}
	// The provider of the guide goes through a proxy that writes down what
	// it sends: what an apply did not send, no answer of the server tells.
	proxied, sent := target.Sent(t)
	cli := acctest.NewCLI(t, configuration).With(append(environmentOf(proxied), fmt.Sprintf(
		"TF_VAR_passwords={%q:%q,%q:%q,%q:%q}", lead, passwords[lead], editor, passwords[editor], member, passwords[member]))...)
	members := func(values string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(cli.Dir, "terraform.tfvars"), []byte(values), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	members(values)

	// The workspace is not there when the plan is made: the role that the
	// server makes with it is looked up during the apply.
	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"),
		"data.mlflow_role.manager will be read during apply", "(depends on a resource or a module with changes pending)",
		"Resources: 13 added, 0 changed, 0 destroyed.")
	plansNothing(t, cli)
	// given is how often the provider gave or took a role so far. Each
	// member was given the role of the team, and the lead that of the
	// managers: the search that is to find nothing later finds these.
	given := func() int {
		requests := sent()
		return len(sentToRoles(requests, "assign")) + len(sentToRoles(requests, "unassign"))
	}
	created := given()
	if created != 4 {
		t.Fatalf("the apply of the guide gave and took roles with %d requests, want the 4 that give them", created)
	}

	// What the server holds.
	if got := s.theWorkspace(t, workspace).Description; got != "Forecasts of the demand planning team." {
		t.Errorf("the workspace of the guide has the description %q", got)
	}
	team, manager := s.theRole(t, teamRole), s.theRole(t, client.ManagerRole)
	lets := func(role client.Role) []string {
		permissions := make([]string, 0, len(role.Permissions))
		for _, permission := range role.Permissions {
			permissions = append(permissions, permissionText(permission.Permission, permission.ResourceType, permission.ResourcePattern))
		}
		slices.Sort(permissions)
		return permissions
	}
	if got, want := lets(team), []string{"READ on experiment *", "USE on workspace *"}; !slices.Equal(got, want) {
		t.Errorf("the role of the team lets %v, want %v", got, want)
	}
	inside := s.admin.InWorkspace(workspace)
	experiment, err := inside.GetExperimentByName(t.Context(), baseline)
	do(t, "read the experiment of the guide", err)
	// Who holds what: the roles of each user, with what a role of the
	// server's own keeps for the user alone.
	holds := func(username string) []string {
		t.Helper()
		roles, err := s.admin.ListUserRoles(t.Context(), username)
		do(t, "list the roles of the user "+username, err)
		var held []string
		for _, role := range roles {
			switch {
			case role.Workspace != workspace:
				held = append(held, "a role in the workspace "+role.Workspace)
			case role.Direct():
				held = append(held, lets(role)...)
			default:
				held = append(held, fmt.Sprintf("the role %s (%d)", role.Name, role.ID))
			}
		}
		slices.Sort(held)
		return held
	}
	ofTheTeam, ofTheManagers := fmt.Sprintf("the role %s (%d)", teamRole, team.ID), fmt.Sprintf("the role %s (%d)", client.ManagerRole, manager.ID)
	for username, want := range map[string][]string{
		lead:   {ofTheManagers, ofTheTeam},
		editor: {"EDIT on experiment " + experiment.ID, ofTheTeam},
		member: {ofTheTeam},
	} {
		if got := holds(username); !slices.Equal(got, want) {
			t.Errorf("the user %q holds %v, want %v", username, got, want)
		}
	}

	// What it lets. A member reads the experiment through the role of the
	// team and changes nothing of it; the one user with a permission of its
	// own does; and the lead alone is told who holds the role of the team.
	as := func(username string) *client.Client {
		return s.as(t, username, passwords[username]).InWorkspace(workspace)
	}
	if read, err := as(member).GetExperiment(t.Context(), experiment.ID); err != nil || read.Name != baseline {
		t.Errorf("the member %q reads the experiment of the team as %+v, %s", member, read, said(err))
	}
	if err := as(member).SetExperimentTag(t.Context(), experiment.ID, "stage", "tuned"); !client.IsPermissionDenied(err) {
		t.Errorf("the member %q tags the experiment of the team: %s, want a refusal", member, said(err))
	}
	do(t, "tag the experiment as the user with a permission of its own", as(editor).SetExperimentTag(t.Context(), experiment.ID, "stage", "tuned"))
	do(t, "take the tag away again", as(editor).DeleteExperimentTag(t.Context(), experiment.ID, "stage"))
	if holders, err := as(lead).ListRoleAssignments(t.Context(), team.ID); err != nil || len(holders) != 3 {
		t.Errorf("the lead %q is told that %d users hold the role of the team, %s; want 3", lead, len(holders), said(err))
	}
	if _, err := as(member).ListRoleAssignments(t.Context(), team.ID); !client.IsPermissionDenied(err) {
		t.Errorf("the member %q asks who holds the role of the team: %s, want a refusal", member, said(err))
	}

	// A later change, as the guide has it. Another description of the
	// workspace has the lookup of the role wait for the apply once more, so
	// the plan does not know the role_id of the assignment of the lead, and
	// lists the assignment as an update in place. The role is the one it was:
	// the apply changes the workspace alone, sends nothing that gives or
	// takes a role, and the lead holds what it held.
	const description = `"Forecasts of the demand planning team."`
	changed := replaced(t, configuration, map[string]string{description: `"Forecasts and their baselines."`})
	cli.Write(t, changed)
	later := cli.Run(t, "apply", "-no-color", "-auto-approve")
	prints(t, later, "data.mlflow_role.manager will be read during apply",
		"mlflow_workspace.planning will be updated in-place",
		fmt.Sprintf("mlflow_role_assignment.lead[%q] will be updated in-place", lead),
		"Plan: 0 to add, 2 to change, 0 to destroy.", "Resources: 0 added, 1 changed, 0 destroyed.")
	lacks(t, later, "the plan of another description", "must be replaced")
	if now := given(); now != created {
		t.Errorf("the apply of another description gave or took roles with %d requests, want none", now-created)
	}
	if got, want := holds(lead), []string{ofTheManagers, ofTheTeam}; !slices.Equal(got, want) {
		t.Errorf("after another description the user %q holds %v, want %v", lead, got, want)
	}
	if got := s.theWorkspace(t, workspace).Description; got != "Forecasts and their baselines." {
		t.Errorf("the workspace of the guide has the description %q after the change", got)
	}

	// The resource in between, as the guide has it for a plan without that
	// line. It is new to the state, so this apply looks the role up once
	// more, after it. From then on another description of the workspace is
	// no change of what the lookup takes the name from, and the version of
	// one member is the version of that member alone: two updates, and
	// nothing about the role or its assignment.
	indirect := withTheResourceInBetween(t, page, changed)
	cli.Write(t, indirect)
	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"), "terraform_data.planning will be created",
		"data.mlflow_role.manager will be read during apply", "(config refers to values not yet known)",
		"Resources: 1 added, 0 changed, 0 destroyed.")
	cli.Write(t, replaced(t, indirect, map[string]string{`"Forecasts and their baselines."`: `"Forecasts, baselines and reviews."`}))
	members(replaced(t, values, map[string]string{member + "   = {}": member + "   = { password_version = 2 }"}))
	planned := cli.Run(t, "plan", "-no-color")
	prints(t, planned, "mlflow_workspace.planning will be updated in-place",
		fmt.Sprintf("mlflow_user.member[%q] will be updated in-place", member), "Plan: 0 to add, 2 to change, 0 to destroy.")
	lacks(t, planned, "the plan of another description and of one new password",
		"must be replaced", "will be read during apply", "# mlflow_role_assignment")
	members(values)
	cli.Write(t, indirect)
	plansNothing(t, cli)

	// The import blocks of the guide to importing, for what is there now.
	id := fmt.Sprint(team.ID)
	blocks := []string{
		replaced(t, blockWith(t, importingGuide, "terraform", "to = mlflow_workspace.team_a"), map[string]string{`"team-a"`: fmt.Sprintf("%q", workspace)}),
		replaced(t, blockWith(t, importingGuide, "terraform", "to = mlflow_user.alice"), map[string]string{
			`id = "alice"`: fmt.Sprintf("id = %q", editor), `username = "alice"`: fmt.Sprintf("username = %q", editor),
		}),
		replaced(t, blockWith(t, importingGuide, "terraform", "to = mlflow_role_permission.read_experiments"), map[string]string{
			`"5"`: fmt.Sprintf("%q", id), `"5/experiment/*"`: fmt.Sprintf("%q", id+"/experiment/*"),
		}),
		replaced(t, blockWith(t, importingGuide, "terraform", "data.mlflow_role.member.id"), map[string]string{`"team-a"`: fmt.Sprintf("%q", workspace)}),
		replaced(t, blockWith(t, importingGuide, "terraform", "to = mlflow_role_assignment.alice_analyst"), map[string]string{
			`"5/alice"`:                    fmt.Sprintf("%q", id+"/"+editor),
			`"team-a/alice/experiment/12"`: fmt.Sprintf("%q", workspace+"/"+editor+"/experiment/"+experiment.ID),
		}),
	}
	importer := acctest.NewCLI(t, strings.Join(blocks, "\n")).With(environmentOf(target)...)
	prints(t, importer.Run(t, "plan", "-no-color", "-generate-config-out=generated.tf"),
		"7 to import, 0 to add, 0 to change, 0 to destroy.")

	// The 13 resources of the guide, and the one in between.
	prints(t, cli.Run(t, "destroy", "-no-color", "-auto-approve"), "Resources: 14 destroyed.")
	// Nothing is left but the experiment, which MLflow keeps deleted: the
	// destroy of the workspace had it moved to the default one.
	if _, err := s.admin.GetWorkspace(t.Context(), workspace); !client.IsNotFound(err) {
		t.Errorf("the workspace of the guide after the destroy: %s, want it gone", said(err))
	}
	for _, username := range []string{lead, editor, member} {
		if _, err := s.admin.GetUser(t.Context(), username); !client.IsNotFound(err) {
			t.Errorf("the user %q after the destroy: %s, want it gone", username, said(err))
		}
	}
	for _, role := range []client.Role{team, manager} {
		if _, err := s.admin.GetRole(t.Context(), role.ID); !client.IsNotFound(err) {
			t.Errorf("the role %q after the destroy: %s, want it gone with its workspace", role.Name, said(err))
		}
	}
	s.removeForGood(t, experiment.ID)
}
