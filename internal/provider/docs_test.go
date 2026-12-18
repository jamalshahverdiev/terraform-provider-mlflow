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
// fragment is written as "hcl", and nothing runs it.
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
