package provider_test

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// gatewayImportID is the ImportStateIdFunc of a resource of the gateway.
func (s site) gatewayImportID(address string) func(*terraform.State) (string, error) {
	return func(state *terraform.State) (string, error) {
		return s.importID(state.RootModule().Resources[address].Primary.Attributes["id"]), nil
	}
}

// The example of the docs has to work as it is printed there.
func TestAccGatewaySecretResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_gateway_secret/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s := place{server: acctest.Plain}.open(t, target)
	key, id, access := "an-api-key-of-the-example", "an-access-key-id-of-the-example", "a-secret-access-key-of-the-example"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.gatewayDestroyed,
		Steps: []resource.TestStep{{
			Config: s.provider + string(example),
			ConfigVariables: config.Variables{
				"openai_api_key": config.StringVariable(key), "aws_access_key_id": config.StringVariable(id),
				"aws_secret_access_key": config.StringVariable(access),
			},
			ConfigStateChecks: []statecheck.StateCheck{
				s.secretIs("mlflow_gateway_secret.openai", heldSecret{
					name: "openai", provider: "openai", value: map[string]string{"api_key": key}, version: 1,
				}),
				s.secretIs("mlflow_gateway_secret.bedrock", heldSecret{
					name: "bedrock", provider: "bedrock", version: 1,
					value:      map[string]string{"aws_access_key_id": id, "aws_secret_access_key": access},
					authConfig: map[string]string{"auth_mode": "access_keys", "aws_region_name": "eu-central-1"},
				}),
			},
		}},
	})
}

// The name and the provider of a secret cannot change: the server answers
// an update of either with a success and keeps what it has. So each is a
// replacement, in one apply, and a model definition of the same
// configuration follows the secret to its new id.
func TestAccGatewaySecretResource_replace(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceEach(allPlaces()), func(t *testing.T, s site) {
		name, renamed, model := acctest.RandomName("secret"), acctest.RandomName("secret"), acctest.RandomName("model")
		value := map[string]string{"api_key": acctest.RandomName("key")}
		with := func(secret string, provider ...string) string {
			return s.secret(secret, value, 1, provider...) +
				s.definitionBlock("this", model, "mlflow_gateway_secret.this.id", "openai", "gpt-4o-mini")
		}
		anotherSecret := statecheck.CompareValue(compare.ValuesDiffer())
		sameDefinition := statecheck.CompareValue(compare.ValuesSame())
		// The secret is replaced and the model definition, which only gets
		// another secret_id, is not.
		replaced := preApply([]plancheck.PlanCheck{
			plancheck.ExpectResourceAction(secretAddress, plancheck.ResourceActionReplace),
			plancheck.ExpectResourceAction(definitionAddress, plancheck.ResourceActionUpdate),
		})
		holds := func(secret, provider string) []statecheck.StateCheck {
			return []statecheck.StateCheck{
				s.secretIs(secretAddress, heldSecret{name: secret, provider: provider, value: value, version: 1}),
				s.definitionIs(definitionAddress, heldDefinition{
					name: model, provider: "openai", model: "gpt-4o-mini", secretOf: secretAddress,
				}),
				anotherSecret.AddStateValue(secretAddress, gatewayIDPath),
				sameDefinition.AddStateValue(definitionAddress, gatewayIDPath),
			}
		}
		oneSecretNamed := func(secret string, gone ...string) func(*terraform.State) error {
			return func(*terraform.State) error {
				if found := s.secretsNamed(t, secret); len(found) != 1 {
					return fmt.Errorf("the server holds %d secrets named %q, want the new one: %+v", len(found), secret, found)
				}
				for _, old := range gone {
					if left := s.secretsNamed(t, old); len(left) > 0 {
						return fmt.Errorf("the replaced secret %q is still on the server: %+v", old, left)
					}
				}
				return nil
			}
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{
				{Config: with(name, `llm_provider = "openai"`), ConfigStateChecks: holds(name, "openai")},
				{
					Config: with(renamed, `llm_provider = "openai"`), ConfigPlanChecks: replaced,
					ConfigStateChecks: holds(renamed, "openai"), Check: oneSecretNamed(renamed, name),
				},
				{
					Config: with(renamed, `llm_provider = "azure"`), ConfigPlanChecks: replaced,
					ConfigStateChecks: holds(renamed, "azure"), Check: oneSecretNamed(renamed),
				},
			},
		})
	})
}

// What becomes of the value, read off what the server shows of it, which
// is its keys and a mask of each value, and off the requests themselves,
// through a proxy between the provider and the server: the value is sent
// when the secret is created and when its version changes, as a whole, and
// at no other time; and no file Terraform writes holds any of it.
//
// The masks tell the values of this test apart because the test chose them
// to. They prove that the server holds a value with that beginning and that
// end, not that it can call a model with it: that takes an endpoint.
func TestAccGatewaySecretResource_value(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceEach(allPlaces()), func(t *testing.T, direct site) {
		s, sent := direct.through(t)
		name := acctest.RandomName("secret")
		first := map[string]string{"access": acctest.RandomName("first"), "secret": acctest.RandomName("first")}
		unsent := map[string]string{"access": acctest.RandomName("unsent"), "secret": acctest.RandomName("unsent")}
		last := map[string]string{"api_key": acctest.RandomName("last")}
		// The auth_config has two entries at first, and one of them later.
		both := map[string]string{"auth_mode": "access_keys", "aws_region_name": "eu-central-1"}
		one := map[string]string{"aws_region_name": "us-east-1"}
		held := func(value, authConfig map[string]string, version int) heldSecret {
			return heldSecret{name: name, value: value, authConfig: authConfig, version: version}
		}
		sameSecret := statecheck.CompareValue(compare.ValuesSame())
		// updates is the check of a step that so many updates were sent so
		// far, and that the last one carried a value, or none.
		updates := func(count int, carries map[string]string) func(*terraform.State) error {
			return func(*terraform.State) error {
				bodies := sentTo(sent(), "secrets/update")
				if len(bodies) != count {
					return fmt.Errorf("%d updates of the secret were sent, want %d: %d requests in all", len(bodies), count, len(sent()))
				}
				if count == 0 {
					return nil
				}
				body := bodies[count-1]
				if carried := strings.Contains(body, `"secret_value"`); carried != (carries != nil) {
					return fmt.Errorf("the update carries a value: %t, want %t", carried, carries != nil)
				}
				for _, value := range []map[string]string{first, unsent, last} {
					for key, element := range value {
						_, wanted := carries[key]
						wanted = wanted && carries[key] == element
						if strings.Contains(body, element) != wanted {
							return fmt.Errorf("the update carries the value of %q: %t, want %t", key, !wanted, wanted)
						}
					}
				}
				return nil
			}
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{
				{
					Config: s.secret(name, first, 1, written("auth_config", both)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.secretIs(secretAddress, held(first, both, 1)),
						sameSecret.AddStateValue(secretAddress, gatewayIDPath),
					},
					Check: all(gatewayInNoFile(t, name, first), updates(0, nil), func(*terraform.State) error {
						// The proxy sees what a request carries: the create
						// had both values in it.
						created := sentTo(sent(), "secrets/create")
						if len(created) != 1 || !strings.Contains(created[0], first["access"]) ||
							!strings.Contains(created[0], first["secret"]) {
							return fmt.Errorf("the proxy saw %d creates, and not one with the value of the secret", len(created))
						}
						return nil
					}),
				},
				{
					// Another value under the same version: Terraform does not
					// see it, and nothing is sent.
					Config:            s.secret(name, unsent, 1, written("auth_config", both)),
					ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{s.secretIs(secretAddress, held(first, both, 1))},
					Check:             updates(0, nil),
				},
				{
					// An update for another reason carries no value, also when
					// the configuration has another one by now: the auth_config,
					// of which one entry goes and one changes. The keys of the
					// value stay what they are, and the plan knows them.
					Config: s.secret(name, unsent, 1, written("auth_config", one)),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretAddress, tfjsonpath.New("secret_value_keys"), knownvalue.SetExact(
							[]knownvalue.Check{knownvalue.StringExact("access"), knownvalue.StringExact("secret")})),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.secretIs(secretAddress, held(first, one, 1)),
						sameSecret.AddStateValue(secretAddress, gatewayIDPath),
					},
					Check: updates(1, nil),
				},
				{
					// Another version sends the whole value: of two keys, the
					// one that is left, and the other two are gone.
					Config: s.secret(name, last, 2, written("auth_config", one)),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectUnknownValue(secretAddress, tfjsonpath.New("secret_value_keys")),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.secretIs(secretAddress, held(last, one, 2)),
						sameSecret.AddStateValue(secretAddress, gatewayIDPath),
					},
					Check: all(updates(2, last), gatewayInNoFile(t, name, first, unsent, last)),
				},
			},
		})
	})
}

// A secret that exists is imported, and its value is not: no call returns
// one. The state then has no version for it, so the plan after the import
// is an update, and the apply sends the value of the configuration, which
// replaces what the server had. With a value that is required, every
// import ends this way.
func TestAccGatewaySecretResource_afterImport(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceEach(allPlaces()), func(t *testing.T, s site) {
		name := acctest.RandomName("secret")
		theirs := map[string]string{"token": acctest.RandomName("theirs")}
		ours := map[string]string{"api_key": acctest.RandomName("ours")}
		made := s.createSecret(t, s.asOwner(), client.GatewaySecretSettings{Name: name, Provider: "openai"}, theirs)
		configuration := s.secret(name, ours, 1, `llm_provider = "openai"`)

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{
				{
					Config:             configuration,
					ResourceName:       secretAddress,
					ImportState:        true,
					ImportStateId:      s.importID(made.ID),
					ImportStatePersist: true,
				},
				{
					Config: configuration,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretAddress, tfjsonpath.New("secret_value_wo_version"), knownvalue.Int64Exact(1)),
						plancheck.ExpectUnknownValue(secretAddress, tfjsonpath.New("secret_value_keys")),
						// Until the apply the server has what it had.
						planCheck(func() {
							if got := s.theSecret(t, name).MaskedValues; fmt.Sprint(got) != fmt.Sprint(masks(theirs)) {
								t.Errorf("before the apply the server shows %v of the value, want %v", got, masks(theirs))
							}
						}),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.secretIs(secretAddress, heldSecret{name: name, provider: "openai", value: ours, version: 1}),
						statecheck.ExpectKnownValue(secretAddress, gatewayIDPath, knownvalue.StringExact(made.ID)),
					},
				},
			},
		})
	})
}

// The auth_config leaves the configuration, and the server: in place where
// an update can take it away, and with a replacement where none can, as the
// release of the lane has it. It is the release that decides, so one place
// shows it; that one entry of several goes in place on every release is a
// step of TestAccGatewaySecretResource_value.
func TestAccGatewaySecretResource_clearing(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s := place{server: acctest.Plain}.open(t, target)
	action, inPlace := s.authConfigClearing()
	name := acctest.RandomName("secret")
	value := map[string]string{"api_key": acctest.RandomName("key")}
	settings := map[string]string{"auth_mode": "access_keys", "aws_region_name": "eu-central-1"}
	// The same secret where the server can clear, and another one where it
	// cannot.
	identity := statecheck.CompareValue(compare.ValuesDiffer())
	if inPlace {
		identity = statecheck.CompareValue(compare.ValuesSame())
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.gatewayDestroyed,
		Steps: []resource.TestStep{
			{
				Config: s.secret(name, value, 1, written("auth_config", settings)),
				ConfigStateChecks: []statecheck.StateCheck{
					s.secretIs(secretAddress, heldSecret{name: name, value: value, authConfig: settings, version: 1}),
					identity.AddStateValue(secretAddress, gatewayIDPath),
				},
			},
			{
				Config:           s.secret(name, value, 1),
				ConfigPlanChecks: preApply(plans(secretAddress, action)),
				ConfigStateChecks: []statecheck.StateCheck{
					s.secretIs(secretAddress, heldSecret{name: name, value: value, version: 1}),
					identity.AddStateValue(secretAddress, gatewayIDPath),
				},
				Check: func(*terraform.State) error {
					if found := s.secretsNamed(t, name); len(found) != 1 {
						return fmt.Errorf("the server holds %d secrets of the name, want one: %+v", len(found), found)
					}
					return nil
				},
			},
		},
	})
}

// The value as a user passes it, in ephemeral variables, with the CLI and
// the provider as programs of their own and everything logged. It is in no
// state, no saved plan, no log and no output, and neither is what the
// server shows of it; and the server shows that it arrived, so the search
// looks for values that were really sent.
func TestAccGatewaySecretResource_valueLeavesNoTrace(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s := place{server: acctest.Plain}.open(t, target)
	name := acctest.RandomName("secret")
	one := map[string]string{"api_key": acctest.RandomName("one"), "organization": acctest.RandomName("org-one")}
	two := map[string]string{"api_key": acctest.RandomName("two"), "organization": acctest.RandomName("org-two")}
	cli := acctest.NewCLI(t, s.provider+block(secretType, "this", fmt.Sprintf("name = %q", name),
		"secret_value_wo = {\n    api_key      = var.api_key\n    organization = var.organization\n  }",
		"secret_value_wo_version = var.value_version")+
		"variable \"api_key\" {\n  type      = string\n  ephemeral = true\n}\n"+
		"variable \"organization\" {\n  type      = string\n  ephemeral = true\n}\n"+
		"variable \"value_version\" {\n  type = number\n}\n")

	var printed strings.Builder
	run := func(value map[string]string, version string, arguments ...string) {
		t.Helper()
		printed.WriteString(cli.With("TF_VAR_api_key="+value["api_key"], "TF_VAR_organization="+value["organization"],
			"TF_VAR_value_version="+version).Run(t, arguments...))
	}
	shows := func(value map[string]string) {
		t.Helper()
		if got := s.theSecret(t, name).MaskedValues; fmt.Sprint(got) != fmt.Sprint(masks(value)) {
			t.Errorf("the server shows %v of the value, want %v", got, masks(value))
		}
	}
	run(one, "1", "plan", "-no-color", "-out=first.plan")
	run(one, "1", "apply", "-no-color", "first.plan")
	shows(one)
	run(two, "2", "plan", "-no-color", "-out=second.plan")
	run(two, "2", "show", "-json", "second.plan")
	run(two, "2", "apply", "-no-color", "second.plan")
	shows(two)
	run(two, "2", "show", "-json")
	run(two, "2", "destroy", "-no-color", "-auto-approve")
	if left := s.secretsNamed(t, name); len(left) > 0 {
		t.Errorf("the destroyed secret is still on the server: %+v", left)
	}

	// The search finds what is there: the name, in the state and the plans.
	found := cli.FilesWith(t, name)
	for _, file := range []string{"terraform.tfstate.backup", "first.plan:tfplan", "second.plan:tfstate"} {
		if !slices.Contains(found, file) {
			t.Errorf("the name of the secret is in %v, and not in %s: the search does not see what it should", found, file)
		}
	}
	trace, err := os.ReadFile(cli.Dir + "/" + acctest.TraceFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/api/3.0/mlflow/gateway/secrets/create", "/api/3.0/mlflow/gateway/secrets/update"} {
		if !strings.Contains(string(trace), route) {
			t.Errorf("the log does not hold the request to %s, so it proves nothing about what the provider sends", route)
		}
	}
	for _, value := range []map[string]string{one, two} {
		for key, element := range value {
			for _, text := range []string{element, masked(element)} {
				if found := cli.FilesWith(t, text); len(found) > 0 {
					t.Errorf("%q of the value of %q is in %v", text, key, found)
				}
				if strings.Contains(printed.String(), text) {
					t.Errorf("the CLI printed %q of the value of %q:\n%s", text, key, printed.String())
				}
			}
		}
	}
}

// What cannot be a secret is said in a sentence, whoever refuses it: the
// provider, or the server, whose reason for an address is passed on.
func TestAccGatewaySecretResource_refused(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s := place{server: acctest.Plain}.open(t, target)
	value := map[string]string{"api_key": "a-value-of-the-test"}
	// The release that takes an auth_config away is the one that started to
	// look at the address in it: both were seen first on the same one.
	_, checksAddress := s.authConfigClearing()
	tests := []struct {
		name  string
		value map[string]string
		lines []string
		// wantError is empty for what a server of the lane accepts.
		wantError string
	}{
		{
			name: "a value without a key", value: map[string]string{},
			wantError: "Attribute secret_value_wo map must contain at least 1 elements, got: 0",
		},
		{
			name: "keys that do not fit the column of the server", value: map[string]string{strings.Repeat("k", 490): "v"},
			wantError: "which is what a server on PostgreSQL takes. The keys of this one need 501.",
		},
		{
			name: "an empty provider", value: value, lines: []string{`llm_provider = ""`},
			wantError: "Attribute llm_provider UTF-8 character count must be between 1 and 64, got: 0",
		},
		{
			name: "an empty auth_config", value: value, lines: []string{"auth_config = {}"},
			wantError: "Attribute auth_config map must contain at least 1 elements, got: 0",
		},
		{
			name: "an address with white space around it", value: value,
			lines:     []string{written("auth_config", map[string]string{"api_base": " https://example.com/v1"})},
			wantError: "The value must not have an api_base that is empty or has white space around it",
		},
		{
			// The test servers take http besides https, for the receiver
			// that stands in for a provider of models.
			name: "an address the server does not call", value: value,
			lines: []string{written("auth_config", map[string]string{"api_base": "ftp://example.com/v1"})},
			wantError: map[bool]string{
				true: "INVALID_PARAMETER_VALUE: Invalid Gateway secret api_base scheme: 'ftp'. Allowed schemes are: 'http', 'https'.",
			}[checksAddress],
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			name := acctest.RandomName("secret")
			step := resource.TestStep{Config: s.secret(name, tc.value, 1, tc.lines...)}
			if tc.wantError != "" {
				step.ExpectError = acctest.ErrorPattern(tc.wantError)
			}
			resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: acctest.ProviderFactories(), Steps: []resource.TestStep{step}})
			if left := s.secretsNamed(t, name); len(left) > 0 {
				t.Errorf("the server holds the secret after the test: %+v", left)
			}
		})
	}
}

// The limits that only a database with columns of a fixed width enforces,
// on PostgreSQL: the longest name and provider and the longest keys that
// the provider lets through are stored, and one character more of each is
// refused by the server. A value and an auth_config have no such limit.
func TestAccGatewaySecretResource_limits(t *testing.T) {
	t.Parallel()
	places := map[acctest.Server][]place{
		acctest.AuthWSPG: {{name: "default-workspace", server: acctest.AuthWSPG}},
	}
	inPlaces(t, places, func(t *testing.T, s site) {
		start := acctest.RandomName("secret")
		name := start + strings.Repeat("ü", 255-len(start))
		provider := strings.Repeat("ü", 64)
		// What the server keeps of these two entries is exactly as long as its
		// column: {"ü": "äöü...last", "kkk…": "***"}, written by Python, which
		// spells a character outside ASCII with six.
		const longestKey = 450
		value := map[string]string{
			"ü": "äöü-" + strings.Repeat("v", 100_000) + "-last", strings.Repeat("k", longestKey): "short",
		}
		settings := map[string]string{strings.Repeat("a", 5_000): strings.Repeat("b", 100_000)}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{{
				Config: s.secret(name, value, 1, fmt.Sprintf("llm_provider = %q", provider), written("auth_config", settings)),
				ConfigStateChecks: []statecheck.StateCheck{
					s.secretIs(secretAddress, heldSecret{name: name, provider: provider, value: value, authConfig: settings, version: 1}),
				},
			}},
		})

		longer := map[string]string{"ü": value["ü"], strings.Repeat("k", longestKey+1): "short"}
		for what, tooLong := range map[string]struct {
			settings client.GatewaySecretSettings
			value    map[string]string
		}{
			"name":     {settings: client.GatewaySecretSettings{Name: name + "ü"}, value: value},
			"provider": {settings: client.GatewaySecretSettings{Name: start, Provider: provider + "ü"}, value: value},
			"key":      {settings: client.GatewaySecretSettings{Name: start}, value: longer},
		} {
			created, err := s.server().CreateGatewaySecret(t.Context(), tooLong.settings, tooLong.value)
			if !client.IsBadRequest(err) {
				t.Errorf("a %s that is one longer is answered with %+v, %v; want the refusal of the database", what, created, err)
			}
		}
		if left := s.secretsNamed(t, start); len(left) > 0 {
			t.Errorf("a refused secret is on the server: %+v", left)
		}
	})
}
