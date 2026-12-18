package provider_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const (
	secretType        = "mlflow_gateway_secret"
	secretAddress     = "mlflow_gateway_secret.this"
	definitionType    = "mlflow_gateway_model_definition"
	definitionAddress = "mlflow_gateway_model_definition.this"
)

var gatewayIDPath = tfjsonpath.New("id")

// oddName is a name in which everything is that a careless provider, or a
// server, would trip over: spaces, a slash, a colon, a quote, another
// script. The server validates nothing about the names of the gateway.
func oddName(kind string) string {
	return acctest.RandomName(kind) + ` with/a:slash "ünd" 日本`
}

// written renders a map of texts as an attribute of a configuration, with
// the keys in their order.
func written(attribute string, value map[string]string) string {
	entries := make([]string, 0, len(value))
	for _, key := range slices.Sorted(maps.Keys(value)) {
		entries = append(entries, fmt.Sprintf("%q = %q", key, value[key]))
	}
	return fmt.Sprintf("%s = { %s }", attribute, strings.Join(entries, ", "))
}

// secret is a configuration with the provider block and one gateway secret.
func (s site) secret(name string, value map[string]string, version int, more ...string) string {
	return s.provider + s.secretBlock("this", name, value, version, more...)
}

// secretBlock renders one gateway secret.
func (s site) secretBlock(label, name string, value map[string]string, version int, more ...string) string {
	lines := append([]string{
		written("secret_value_wo", value), fmt.Sprintf("secret_value_wo_version = %d", version),
	}, more...)
	return block(secretType, label, s.lines(name, lines...)...)
}

// definitionBlock renders one model definition. secretID is an expression:
// a reference to a secret of the configuration, or an id in quotes.
func (s site) definitionBlock(label, name, secretID, provider, model string) string {
	return block(definitionType, label, s.lines(name,
		"secret_id = "+secretID, fmt.Sprintf("llm_provider = %q", provider), fmt.Sprintf("model_name = %q", model))...)
}

// masked is what a server shows of a value of a secret, as it was measured
// on the tested releases: the first three and the last four characters of
// a value of eight or more, and three stars for a shorter one. It is the
// one thing a server lets anybody see of a value it holds, so it is how a
// test tells one value from another. The values of the tests are random,
// and long enough for their masks to differ.
func masked(value string) string {
	characters := []rune(value)
	if len(characters) < 8 {
		return "***"
	}
	return string(characters[:3]) + "..." + string(characters[len(characters)-4:])
}

// masks returns what the server shows of a value with several keys.
func masks(value map[string]string) map[string]string {
	shown := map[string]string{}
	for key, element := range value {
		shown[key] = masked(element)
	}
	return shown
}

// heldSecret is what a test expects the server to hold for a secret.
type heldSecret struct {
	name, provider string
	// value is what the server was sent: the test looks for its keys and
	// its masks.
	value      map[string]string
	authConfig map[string]string
	// version is what the state has to say about the value.
	version int
	// workspace is the workspace; empty stands for the one of the site.
	workspace string
}

// secretIs is a state check with two halves. The server, asked through the
// second client for the id in the state, has to hold what the test expects;
// and the state has to say what the server says, attribute by attribute,
// and nothing of the value but the names of its keys.
func (s site) secretIs(address string, want heldSecret) statecheck.StateCheck {
	return secretIs{site: s, address: address, want: want}
}

type secretIs struct {
	site    site
	address string
	want    heldSecret
}

func (c secretIs) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	resp.Error = c.check(ctx, req.State)
}

func (c secretIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	workspace := c.want.workspace
	if workspace == "" {
		workspace = c.site.workspace
	}
	id := fmt.Sprint(attributes["id"])
	onServer, err := c.site.in(workspace).GetGatewaySecret(ctx, id)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the gateway secret %q of the state: %w", c.address, id, err)
	}

	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	// The server against what the test expects.
	differ("name on the server", onServer.Name, c.want.name)
	differ("provider on the server", onServer.Provider, c.want.provider)
	differ("auth_config on the server", orEmpty(onServer.AuthConfig), orEmpty(c.want.authConfig))
	differ("masked values on the server", onServer.MaskedValues, masks(c.want.value))

	// The state against the server. What the server does not have is null
	// in the state, not empty.
	var provider, authConfig any
	if onServer.Provider != "" {
		provider = onServer.Provider
	}
	if len(onServer.AuthConfig) > 0 {
		authConfig = onServer.AuthConfig
	}
	differ("name in the state", attributes["name"], onServer.Name)
	differ("llm_provider in the state", attributes["llm_provider"], provider)
	differ("auth_config in the state", attributes["auth_config"], authConfig)
	differ("secret_value_keys in the state", sortedTexts(attributes["secret_value_keys"]), onServer.Keys())
	differ("workspace in the state", attributes["workspace"], workspace)
	differ("created_at in the state", attributes["created_at"], onServer.CreatedAt)
	// The second client reads the time as the provider does, so the two
	// agree also when neither reads it at all.
	if onServer.CreatedAt <= 0 {
		problems = append(problems, fmt.Sprintf("created_at on the server: %d, want a time", onServer.CreatedAt))
	}
	differ("secret_value_wo_version in the state", attributes["secret_value_wo_version"], c.want.version)
	differ("secret_value_wo in the state", attributes["secret_value_wo"], nil)
	// Nothing of a value, masked or not, is anywhere in the state.
	for key, element := range c.want.value {
		for _, text := range []string{element, masked(element)} {
			if text != "***" && strings.Contains(fmt.Sprint(attributes), text) {
				problems = append(problems, fmt.Sprintf("the state holds %q of the value of %q", text, key))
			}
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s (gateway secret %q):\n  %s", c.address, id, strings.Join(problems, "\n  "))
	}
	return nil
}

// sortedTexts reads a set of texts of a state.
func sortedTexts(value any) []string {
	elements, _ := value.([]any)
	texts := make([]string, len(elements))
	for i, element := range elements {
		texts[i] = fmt.Sprint(element)
	}
	slices.Sort(texts)
	return texts
}

// heldDefinition is what a test expects the server to hold for a model
// definition.
type heldDefinition struct {
	name, provider, model string
	// secretOf is the address of the secret of the configuration whose id
	// the model definition has to name, and secretID an id itself.
	secretOf, secretID string
	// workspace is the workspace; empty stands for the one of the site.
	workspace string
}

// definitionIs is secretIs for a model definition.
func (s site) definitionIs(address string, want heldDefinition) statecheck.StateCheck {
	return definitionIs{site: s, address: address, want: want}
}

type definitionIs struct {
	site    site
	address string
	want    heldDefinition
}

func (c definitionIs) CheckState(
	ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse,
) {
	resp.Error = c.check(ctx, req.State)
}

func (c definitionIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	workspace := c.want.workspace
	if workspace == "" {
		workspace = c.site.workspace
	}
	secretID := c.want.secretID
	if c.want.secretOf != "" {
		secret, err := attributesOf(state, c.want.secretOf)
		if err != nil {
			return err
		}
		secretID = fmt.Sprint(secret["id"])
	}
	id := fmt.Sprint(attributes["id"])
	onServer, err := c.site.in(workspace).GetGatewayModelDefinition(ctx, id)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the model definition %q of the state: %w", c.address, id, err)
	}

	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	differ("name on the server", onServer.Name, c.want.name)
	differ("secret_id on the server", onServer.SecretID, secretID)
	differ("provider on the server", onServer.Provider, c.want.provider)
	differ("model_name on the server", onServer.ModelName, c.want.model)

	differ("name in the state", attributes["name"], onServer.Name)
	differ("secret_id in the state", attributes["secret_id"], onServer.SecretID)
	differ("llm_provider in the state", attributes["llm_provider"], onServer.Provider)
	differ("model_name in the state", attributes["model_name"], onServer.ModelName)
	differ("workspace in the state", attributes["workspace"], workspace)
	differ("created_at in the state", attributes["created_at"], onServer.CreatedAt)
	if onServer.CreatedAt <= 0 {
		problems = append(problems, fmt.Sprintf("created_at on the server: %d, want a time", onServer.CreatedAt))
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s (model definition %q):\n  %s", c.address, id, strings.Join(problems, "\n  "))
	}
	return nil
}

// gatewayDestroyed is the CheckDestroy of the resources of the gateway:
// nothing of the last state is left on the server.
func (s site) gatewayDestroyed(state *terraform.State) error {
	checked := 0
	for address, resource := range state.RootModule().Resources {
		if strings.HasPrefix(address, "data.") {
			// What a data source looked up was not the test's to destroy.
			continue
		}
		attributes := resource.Primary.Attributes
		server := s.in(attributes["workspace"])
		var err error
		switch resource.Type {
		case secretType:
			_, err = server.GetGatewaySecret(context.Background(), attributes["id"])
		case definitionType:
			_, err = server.GetGatewayModelDefinition(context.Background(), attributes["id"])
		case endpointType:
			_, err = server.GetGatewayEndpoint(context.Background(), attributes["id"])
		case budgetType:
			_, err = server.GetBudgetPolicy(context.Background(), attributes["id"])
		default:
			continue
		}
		switch {
		case err == nil:
			return fmt.Errorf("%s: %s is still on the server", address, attributes["id"])
		case !client.IsNotFound(err):
			return fmt.Errorf("%s: %s on the server: %w", address, attributes["id"], err)
		}
		checked++
	}
	if checked == 0 {
		return errors.New("the last state holds nothing of the gateway, so the destroy was not checked")
	}
	return nil
}

// secretsNamed asks the server for the secrets of the site with a name:
// one, or none.
func (s site) secretsNamed(t *testing.T, name string) []client.GatewaySecret {
	t.Helper()
	all, err := s.server().ListGatewaySecrets(t.Context())
	if err != nil {
		t.Fatalf("list the gateway secrets: %v", err)
	}
	return slices.DeleteFunc(all, func(secret client.GatewaySecret) bool { return secret.Name != name })
}

// theSecret is secretsNamed for a name that has to be there.
func (s site) theSecret(t *testing.T, name string) client.GatewaySecret {
	t.Helper()
	found := s.secretsNamed(t, name)
	if len(found) != 1 {
		t.Fatalf("the server holds %d gateway secrets named %q, want one: %+v", len(found), name, found)
	}
	return found[0]
}

// definitionsNamed is secretsNamed for model definitions.
func (s site) definitionsNamed(t *testing.T, name string) []client.GatewayModelDefinition {
	t.Helper()
	all, err := s.server().ListGatewayModelDefinitions(t.Context(), "")
	if err != nil {
		t.Fatalf("list the model definitions: %v", err)
	}
	return slices.DeleteFunc(all, func(definition client.GatewayModelDefinition) bool { return definition.Name != name })
}

// theDefinition is definitionsNamed for a name that has to be there.
func (s site) theDefinition(t *testing.T, name string) client.GatewayModelDefinition {
	t.Helper()
	found := s.definitionsNamed(t, name)
	if len(found) != 1 {
		t.Fatalf("the server holds %d model definitions named %q, want one: %+v", len(found), name, found)
	}
	return found[0]
}

// createSecret makes a secret behind Terraform's back, as a user of the
// server, and removes it when the test is over if it is still there.
func (s site) createSecret(
	t *testing.T, as *client.Client, settings client.GatewaySecretSettings, value map[string]string,
) client.GatewaySecret {
	t.Helper()
	created, err := as.CreateGatewaySecret(t.Context(), settings, value)
	if err != nil {
		t.Fatalf("create the gateway secret %q behind Terraform's back: %v", settings.Name, err)
	}
	server, cleanup := s.server(), context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := server.DeleteGatewaySecret(cleanup, created.ID); err != nil && !client.IsNotFound(err) &&
			!client.IsWorkspaceMissing(err) {
			t.Errorf("delete the gateway secret %q: %v", created.ID, err)
		}
	})
	return created
}

// createDefinition is createSecret for a model definition. Its cleanup runs
// before the one of its secret, which was made first.
func (s site) createDefinition(
	t *testing.T, as *client.Client, settings client.GatewayModelDefinitionSettings,
) client.GatewayModelDefinition {
	t.Helper()
	created, err := as.CreateGatewayModelDefinition(t.Context(), settings)
	if err != nil {
		t.Fatalf("create the model definition %q behind Terraform's back: %v", settings.Name, err)
	}
	server, cleanup := s.server(), context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := server.DeleteGatewayModelDefinition(cleanup, created.ID); err != nil && !client.IsNotFound(err) &&
			!client.IsWorkspaceMissing(err) {
			t.Errorf("delete the model definition %q: %v", created.ID, err)
		}
	})
	return created
}

// through returns the site with its provider pointed at a proxy that writes
// down every request, and the function that returns them.
func (s site) through(t *testing.T) (site, func() []acctest.Request) {
	t.Helper()
	proxied, sent := s.target.Sent(t)
	if !strings.Contains(s.provider, s.target.URL) {
		t.Fatalf("the provider block does not name the address %s of the server:\n%s", s.target.URL, s.provider)
	}
	s.provider = strings.Replace(s.provider, fmt.Sprintf("%q", s.target.URL), fmt.Sprintf("%q", proxied.URL), 1)
	return s, sent
}

// sentTo returns the bodies of the requests that went to a route of the
// gateway, such as "secrets/update".
func sentTo(requests []acctest.Request, route string) []string {
	var bodies []string
	for _, request := range requests {
		if strings.HasSuffix(request.Path, "/api/3.0/mlflow/gateway/"+route) {
			bodies = append(bodies, request.Body)
		}
	}
	return bodies
}

// gatewayInNoFile is the check of a step that no file Terraform wrote for
// this test holds a value of a secret, nor what the server shows of one,
// and that the search looks where it should: the state holds the marker.
func gatewayInNoFile(t *testing.T, marker string, values ...map[string]string) func(*terraform.State) error {
	return func(*terraform.State) error {
		if found := acctest.FilesOfTestWith(t, marker, marker); !slices.Contains(found, "terraform.tfstate") {
			return fmt.Errorf("the search for secrets does not see the state: %q is in %v", marker, found)
		}
		for _, value := range values {
			for key, element := range value {
				for _, text := range []string{element, masked(element)} {
					if found := acctest.FilesOfTestWith(t, marker, text); len(found) > 0 {
						return fmt.Errorf("%q of the value of %q is in %v", text, key, found)
					}
				}
			}
		}
		return nil
	}
}

// authConfigClearing is what the plan does to a secret whose auth_config
// leaves the configuration. It is read from the release the lane declares
// and the capability table, never from what the server reports.
func (s site) authConfigClearing() (action plancheck.ResourceActionType, inPlace bool) {
	if capability.Check(s.target.Declared, capability.GatewaySecretClearing) == nil {
		return plancheck.ResourceActionUpdate, true
	}
	return plancheck.ResourceActionReplace, false
}
