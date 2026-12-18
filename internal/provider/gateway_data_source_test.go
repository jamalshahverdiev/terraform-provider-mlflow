package provider_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// What a user who is not an administrator is told who looks up a secret, a
// model definition and an endpoint of somebody else. On a server without
// workspaces such a user reads them, and the data sources return them. On a
// server with workspaces the lists show them and the server refuses to read
// them: the data source says that, with the id, and calls nothing missing.
// By its id the refusal is all there is to say, which is also the server's
// answer for an object that does not exist.
func TestAccGatewayDataSources_ofSomebodyElse(t *testing.T) {
	t.Parallel()
	places := asMember()
	places[acctest.Auth] = []place{{name: "non-admin", server: acctest.Auth, nonAdmin: true}}
	inPlaces(t, places, func(t *testing.T, s site) {
		// Made by the administrator, behind Terraform's back.
		secret := s.createSecret(t, s.server(), client.GatewaySecretSettings{
			Name: acctest.RandomName("secret"), Provider: "openai", AuthConfig: map[string]string{"aws_region_name": "eu-central-1"},
		}, map[string]string{"api_key": acctest.RandomName("key")})
		definition := s.createDefinition(t, s.server(), client.GatewayModelDefinitionSettings{
			Name: acctest.RandomName("model"), SecretID: secret.ID, Provider: "openai", ModelName: "gpt-4o-mini",
		})
		endpoint := s.createEndpoint(t, s.server(), endpointName(), definition.ID)
		held := map[string][2]string{
			secretType: {secret.Name, secret.ID}, definitionType: {definition.Name, definition.ID}, endpointType: {endpoint.Name, endpoint.ID},
		}
		is := func(dataType, attribute string, want knownvalue.Check) statecheck.StateCheck {
			return statecheck.ExpectKnownValue("data."+dataType+".theirs", tfjsonpath.New(attribute), want)
		}
		byName, byID := "", ""
		for _, dataType := range []string{secretType, definitionType, endpointType} {
			byName += s.dataBlock(dataType, "theirs", fmt.Sprintf("name = %q", held[dataType][0]))
			byID += s.dataBlock(dataType, "theirs", fmt.Sprintf("id = %q", held[dataType][1]))
		}
		named := func(dataType string) statecheck.StateCheck {
			return is(dataType, "name", knownvalue.StringExact(held[dataType][0]))
		}
		within := func(dataType string) statecheck.StateCheck {
			return is(dataType, "workspace", knownvalue.StringExact(s.workspace))
		}
		found := []statecheck.StateCheck{
			named(secretType), named(definitionType), named(endpointType),
			within(secretType), within(definitionType), within(endpointType),
			is(secretType, "id", knownvalue.StringExact(secret.ID)),
			is(secretType, "llm_provider", knownvalue.StringExact("openai")),
			is(secretType, "auth_config", knownvalue.MapExact(map[string]knownvalue.Check{"aws_region_name": knownvalue.StringExact("eu-central-1")})),
			is(secretType, "secret_value_keys", knownvalue.SetExact([]knownvalue.Check{knownvalue.StringExact("api_key")})),
			is(secretType, "created_at", knownvalue.Int64Exact(int64(secret.CreatedAt))),
			is(definitionType, "id", knownvalue.StringExact(definition.ID)),
			is(definitionType, "secret_id", knownvalue.StringExact(secret.ID)),
			is(definitionType, "model_name", knownvalue.StringExact("gpt-4o-mini")),
			is(endpointType, "id", knownvalue.StringExact(endpoint.ID)),
			is(endpointType, "usage_tracking", knownvalue.Bool(false)),
			is(endpointType, "models", knownvalue.ListExact([]knownvalue.Check{knownvalue.ObjectExact(map[string]knownvalue.Check{
				"model_definition_id": knownvalue.StringExact(definition.ID), "linkage_type": knownvalue.StringExact(primary),
				"weight": knownvalue.Float32Exact(1), "fallback_order": knownvalue.Null(),
			})})),
		}
		steps := []resource.TestStep{
			{Config: s.provider + byName, ConfigStateChecks: found},
			{Config: s.provider + byID, ConfigStateChecks: found},
		}
		if s.target.Server.HasWorkspaces() {
			kinds := []struct{ dataType, keeper, noun string }{
				{secretType, "a gateway secret", "gateway secret"}, {definitionType, "a model definition", "model definition"},
				{endpointType, "an endpoint", "endpoint"},
			}
			listed, refused := make([]string, 0, len(kinds)), make([]string, 0, len(kinds)+1)
			for _, kind := range kinds {
				listed = append(listed, acctest.ErrorPattern(fmt.Sprintf("The server lists %s named %q in the workspace %q, with the id %s, "+
					"and refuses the provider's user to read it", kind.keeper, held[kind.dataType][0], s.workspace, held[kind.dataType][1])).String())
				refused = append(refused, acctest.ErrorPattern("Cannot read the "+kind.noun).String())
			}
			steps = []resource.TestStep{
				{Config: s.provider + byName, ExpectError: inAnyOrder(listed...)},
				{Config: s.provider + byID, ExpectError: inAnyOrder(append(refused, acctest.ErrorPattern("Permission denied").String())...)},
			}
		}
		resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: acctest.ProviderFactories(), Steps: steps})
		// As the server would have it, asked directly as the same user: the
		// lists show all three, whoever asks.
		secrets, err := s.asOwner().ListGatewaySecrets(t.Context())
		do(t, "list the secrets as the provider's user", err)
		if _, err := s.asOwner().GetGatewayEndpoint(t.Context(), endpoint.ID); len(secrets) == 0 ||
			client.IsPermissionDenied(err) != s.target.Server.HasWorkspaces() {
			t.Errorf("the server lists %d secrets to the provider's user and answers its read of the endpoint with %v", len(secrets), err)
		}
	})
}

// The examples of the docs have to work as they are printed there: each
// looks something up by its name that another configuration made, and
// builds on it.
func TestAccGatewayDataSources_examples(t *testing.T) {
	var examples string
	for _, name := range []string{"mlflow_gateway_secret", "mlflow_gateway_model_definition", "mlflow_gateway_endpoint"} {
		example, err := os.ReadFile("../../examples/data-sources/" + name + "/data-source.tf")
		if err != nil {
			t.Fatal(err)
		}
		examples += string(example)
	}
	// In a workspace of its own, which the provider works in: the examples
	// name none, and the other examples have objects of the same names.
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS, ownWorkspace: true}.open(t, target)
	provider := acctest.ProviderBlock{
		TrackingURI: s.target.URL, Username: acctest.AdminUsername, Password: acctest.AdminPassword, Workspace: s.workspace,
	}.String()
	// What the examples look up, made behind Terraform's back.
	secret := s.createSecret(t, s.server(), client.GatewaySecretSettings{Name: "openai", Provider: "openai"},
		map[string]string{"api_key": "an-api-key-of-the-example"})
	definition := s.createDefinition(t, s.server(), client.GatewayModelDefinitionSettings{
		Name: "gpt-4o-mini", SecretID: secret.ID, Provider: "openai", ModelName: "gpt-4o-mini",
	})
	s.createEndpoint(t, s.server(), "chat", definition.ID)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.gatewayDestroyed,
		Steps: []resource.TestStep{{
			Config: provider + examples,
			ConfigStateChecks: []statecheck.StateCheck{
				s.definitionIs("mlflow_gateway_model_definition.gpt_4o", heldDefinition{
					name: "gpt-4o", provider: "openai", model: "gpt-4o", secretID: secret.ID,
				}),
				s.endpointIs("mlflow_gateway_endpoint.summaries", heldEndpoint{
					name: "summaries", models: []routed{{id: definition.ID, linkage: primary}},
				}),
				statecheck.ExpectKnownOutputValue("chat_models", knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact(definition.ID)})),
			},
			Check: s.noExperimentOfTheServer(t, "summaries"),
		}},
	})
}
