package provider_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

const serverAddress = "data.mlflow_server.this"

const serverDataSource = `
data "mlflow_server" "this" {}
`

// text is a check for a string attribute that is null when the server did
// not say.
func text(value string) knownvalue.Check {
	if value == "" {
		return knownvalue.Null()
	}
	return knownvalue.StringExact(value)
}

// serverIs checks every attribute of the data source against what a server
// has to be.
func serverIs(want capability.ServerInfo) []statecheck.StateCheck {
	attribute := func(name string, check knownvalue.Check) statecheck.StateCheck {
		return statecheck.ExpectKnownValue(serverAddress, tfjsonpath.New(name), check)
	}
	return []statecheck.StateCheck{
		attribute("version", text(want.Version.String())),
		attribute("store_type", text(want.StoreType)),
		attribute("workspaces_enabled", knownvalue.Bool(want.WorkspacesEnabled)),
		attribute("gateway_enabled", knownvalue.Bool(want.GatewayEnabled)),
		attribute("auth_enabled", knownvalue.Bool(want.AuthEnabled)),
		attribute("current_user", text(want.CurrentUser)),
		attribute("is_admin", knownvalue.Bool(want.IsAdmin)),
	}
}

// reported asks the server through the second client and fails the test
// when that is not what the lane declares. The data source is then checked
// against the one value both agree on.
func reported(t *testing.T, target acctest.Target) capability.ServerInfo {
	t.Helper()
	info, err := target.Client(t).Server(t.Context())
	if err != nil {
		t.Fatalf("second client: %v", err)
	}
	if info != target.Declared {
		t.Fatalf("the server reports\n  %+v\nand the lane declares\n  %+v", info, target.Declared)
	}
	return info
}

func TestAccServerDataSource(t *testing.T) {
	for _, server := range []acctest.Server{acctest.Plain, acctest.Auth, acctest.AuthWS} {
		t.Run(string(server), func(t *testing.T) {
			target := acctest.Use(t, server)
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{{
					Config:            target.ProviderConfig() + serverDataSource,
					ConfigStateChecks: serverIs(reported(t, target)),
				}},
			})
		})
	}
}

// The example in the docs has to work as it is printed there, its check
// block included: Terraform only warns when a check block fails, so the
// step would pass with a condition that is false.
func TestAccServerDataSource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/data-sources/mlflow_server/data-source.tf")
	if err != nil {
		t.Fatal(err)
	}
	for _, server := range []acctest.Server{acctest.Plain, acctest.Auth} {
		t.Run(string(server), func(t *testing.T) {
			target := acctest.Use(t, server)
			want := reported(t, target)
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{{
					Config: target.ProviderConfig() + string(example),
					ConfigStateChecks: append(serverIs(want),
						statecheck.ExpectKnownOutputValueAtPath("mlflow", tfjsonpath.New("version"),
							knownvalue.StringExact(want.Version.String())),
						statecheck.ExpectKnownOutputValueAtPath("mlflow", tfjsonpath.New("auth_enabled"),
							knownvalue.Bool(want.AuthEnabled)),
						acctest.ChecksPass("provider_user_is_admin"),
					),
				}},
			})
		})
	}
}

// A tracking URI copied from a browser ends with a slash. The provider has
// to drop it, and not send paths with a doubled slash, which MLflow happens
// to answer and a proxy in front of it may not. What the provider sends is
// read off a proxy between the two.
func TestAccServerDataSource_trailingSlash(t *testing.T) {
	for _, server := range []acctest.Server{acctest.Plain, acctest.Auth, acctest.AuthWS} {
		t.Run(string(server), func(t *testing.T) {
			target := acctest.Use(t, server)
			want := reported(t, target)
			prefix := pathOf(t, target.URL)
			recorded, paths := target.Recorded(t)
			recorded.URL += "/"
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{{
					Config:            recorded.ProviderConfig() + serverDataSource,
					ConfigStateChecks: serverIs(want),
				}},
			})
			allowed := []string{
				prefix + "/version", prefix + "/api/3.0/mlflow/server-info", prefix + "/api/2.0/mlflow/users/current",
			}
			sent := paths()
			if len(sent) == 0 {
				t.Fatal("no request went through the proxy; the test saw nothing of what the provider sends")
			}
			for _, path := range sent {
				if !slices.Contains(allowed, path) {
					t.Errorf("the provider sent %q; with the trailing slash dropped it sends only %v", path, allowed)
				}
			}
		})
	}
}

// pathOf returns the path of an address: the static prefix of a server
// that has one, and nothing otherwise.
func pathOf(t *testing.T, address string) string {
	t.Helper()
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Path
}

// withPath returns the address with another path.
func withPath(t *testing.T, address, path string) string {
	t.Helper()
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path = path
	return parsed.String()
}

// The server behind a static prefix is one of the lane's servers, and its
// address carries the prefix. This is the promise of the docs for
// tracking_uri, "including the static prefix", against a real server.
func TestAccServerDataSource_staticPrefix(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	if pathOf(t, target.URL) == "" {
		t.Fatalf("the server %q at %s has no static prefix; test/server/compose.yaml gives it one", target.Server, target.URL)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{{
			Config:            target.ProviderConfig() + serverDataSource,
			ConfigStateChecks: serverIs(reported(t, target)),
		}},
	})
}

// A tracking URI with a wrong path: without the static prefix of a server
// that has one, or with one the server does not have. Whoever the user is,
// the error has to say that the address is not MLflow's and name the
// prefix. A user who is not an administrator is the hard case: the newest
// release answers such a user with "Permission denied" for any path it does
// not know.
func TestAccServerDataSource_wrongPrefix(t *testing.T) {
	tests := []struct {
		name   string
		server acctest.Server
		// wrong makes the wrong address from the right one.
		wrong func(t *testing.T, address string) string
	}{
		{name: "the prefix is missing", server: acctest.AuthWS, wrong: func(t *testing.T, address string) string {
			return withPath(t, address, "")
		}},
		{name: "another prefix", server: acctest.AuthWS, wrong: func(t *testing.T, address string) string {
			return withPath(t, address, "/tracking")
		}},
		{name: "a prefix the server does not have", server: acctest.Auth, wrong: func(_ *testing.T, address string) string {
			return address + "/mlflow"
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			target := acctest.Use(t, tc.server)
			admin := target.Client(t)
			username, password := acctest.RandomName("user"), acctest.RandomName("password")
			if _, err := admin.CreateUser(t.Context(), username, password); err != nil {
				t.Fatalf("create the user: %v", err)
			}
			// The context of the test is cancelled before the cleanup runs.
			cleanup := context.WithoutCancel(t.Context())
			t.Cleanup(func() {
				if err := admin.DeleteUser(cleanup, username); err != nil {
					t.Errorf("delete the user %q: %v", username, err)
				}
			})

			wrong := tc.wrong(t, target.URL)
			notMLflow := acctest.ErrorPattern(wrong + " does not answer like an MLflow server of release " +
				capability.Oldest().String() + " or newer; check that the tracking URI is the address of the server, " +
				"with its static prefix if it has one")
			block := func(username, password string) string {
				return acctest.ProviderBlock{TrackingURI: wrong, Username: username, Password: password}.String()
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{
					{Config: block(acctest.AdminUsername, acctest.AdminPassword) + serverDataSource, ExpectError: notMLflow},
					{Config: block(username, password) + serverDataSource, ExpectError: notMLflow},
					{
						// Without credentials the auth app says nothing about
						// paths; that they are missing is the first thing wrong.
						Config:      acctest.ProviderBlock{TrackingURI: wrong}.String() + serverDataSource,
						ExpectError: acctest.ErrorPattern("authentication failed: the MLflow server at " + wrong),
					},
				},
			})
		})
	}
}

// MLflow refuses a request whose Host header is not on its list, before it
// looks at the credentials, and its list is localhost and the private
// networks unless the server was started with another. A user who reaches
// MLflow by a DNS name meets this first. The version route is exempt, so the
// provider must not conclude from it that the server will talk to it.
func TestAccServerDataSource_hostRefused(t *testing.T) {
	for _, server := range []acctest.Server{acctest.Plain, acctest.Auth, acctest.AuthWS} {
		t.Run(string(server), func(t *testing.T) {
			target := acctest.Use(t, server).AddressedAs(t, "mlflow.example.com")
			address, err := url.Parse(target.URL)
			if err != nil {
				t.Fatalf("the address of the proxy: %v", err)
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{{
					Config: target.ProviderConfig() + serverDataSource,
					ExpectError: acctest.ErrorPattern("the MLflow server at " + target.URL + " refuses requests " +
						`addressed to the host "` + address.Host + `": unless it is told otherwise, it accepts only ` +
						"localhost and private network addresses. Start the server with --allowed-hosts or the " +
						"MLFLOW_SERVER_ALLOWED_HOSTS environment variable"),
				}},
			})
		})
	}
}

func TestAccServerDataSource_wrongPassword(t *testing.T) {
	for _, server := range []acctest.Server{acctest.Auth, acctest.AuthWS} {
		t.Run(string(server), func(t *testing.T) {
			target := acctest.Use(t, server)
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{{
					Config: target.ProviderConfigAs(acctest.AdminUsername, "not-the-password-0000") + serverDataSource,
					ExpectError: acctest.ErrorPattern(
						`authentication failed: the MLflow server at ` + target.URL +
							` rejected the password of user "admin": GET /version: HTTP 401`),
				}},
			})
		})
	}
}

func TestAccServerDataSource_noCredentials(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{{
			Config: acctest.ProviderBlock{TrackingURI: target.URL}.String() + serverDataSource,
			ExpectError: acctest.ErrorPattern(
				"authentication failed: the MLflow server at " + target.URL +
					" asks for credentials and the provider has none; set username and password, or token"),
		}},
	})
}

// The basic-auth app accepts no tokens, so a token is the same to it as
// no credentials; the error has to name the token.
func TestAccServerDataSource_tokenOnTheBasicAuthApp(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{{
			Config: acctest.ProviderBlock{TrackingURI: target.URL, Token: "some-token"}.String() + serverDataSource,
			ExpectError: acctest.ErrorPattern("authentication failed: the MLflow server at " + target.URL +
				" rejected the token"),
		}},
	})
}

// A user who is not an administrator can use the provider, and the data
// source says who they are.
func TestAccServerDataSource_nonAdmin(t *testing.T) {
	for _, server := range []acctest.Server{acctest.Auth, acctest.AuthWS} {
		t.Run(string(server), func(t *testing.T) {
			target := acctest.Use(t, server)
			admin := target.Client(t)
			username, password := acctest.RandomName("user"), acctest.RandomName("password")
			created, err := admin.CreateUser(t.Context(), username, password)
			if err != nil {
				t.Fatalf("create the user: %v", err)
			}
			// The context of the test is cancelled before the cleanup runs.
			cleanup := context.WithoutCancel(t.Context())
			t.Cleanup(func() {
				if err := admin.DeleteUser(cleanup, username); err != nil {
					t.Errorf("delete the user %q: %v", username, err)
				}
			})
			if created.Username != username || created.IsAdmin {
				t.Fatalf("the server created %+v, want the user %q without the admin flag", created, username)
			}

			want := reported(t, target)
			want.CurrentUser, want.IsAdmin = username, false
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{{
					Config:            target.ProviderConfigAs(username, password) + serverDataSource,
					ConfigStateChecks: serverIs(want),
				}},
			})
		})
	}
}

// A shell that is set up for the mlflow command needs no provider block.
func TestAccServerDataSource_environment(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	want := reported(t, target)
	t.Setenv("MLFLOW_TRACKING_URI", target.URL)
	t.Setenv("MLFLOW_TRACKING_USERNAME", acctest.AdminUsername)
	t.Setenv("MLFLOW_TRACKING_PASSWORD", acctest.AdminPassword)
	// MLflow's client prefers the user over a token, and so does the
	// provider: with the token in use the server would refuse.
	t.Setenv("MLFLOW_TRACKING_TOKEN", "a-token-the-server-would-refuse")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{{
			Config:            "provider \"mlflow\" {}\n" + serverDataSource,
			ConfigStateChecks: serverIs(want),
		}},
	})
}

// The configuration wins over the environment, attribute by attribute.
func TestAccServerDataSource_configurationWinsOverEnvironment(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	want := reported(t, target)
	t.Setenv("MLFLOW_TRACKING_URI", "http://127.0.0.1:1")
	t.Setenv("MLFLOW_TRACKING_USERNAME", "somebody-else")
	t.Setenv("MLFLOW_TRACKING_PASSWORD", "not-the-password-0000")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{{
			Config:            target.ProviderConfig() + serverDataSource,
			ConfigStateChecks: serverIs(want),
		}},
	})
}

// The data source is what a user reads to find out why something else
// fails, so it has to work with a workspace the server cannot have.
func TestAccServerDataSource_workspaceOnAServerWithoutWorkspaces(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{{
			Config:            acctest.ProviderBlock{TrackingURI: target.URL, Workspace: "team-a"}.String() + serverDataSource,
			ConfigStateChecks: serverIs(reported(t, target)),
		}},
	})
}

// A server older than the oldest supported release is refused with both
// releases named. No such server can be a lane, because its image cannot
// run the auth app; a stand-in answers the one question that decides.
func TestAccServerDataSource_serverTooOld(t *testing.T) {
	if !acctest.Enabled() {
		t.Skip("acceptance tests run with TF_ACC=1; use make testacc")
	}
	asked := 0
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Path != "/version" {
			t.Errorf("the provider went on to %s after a version it must refuse", r.URL.Path)
		}
		_, _ = fmt.Fprint(w, "3.12.0")
	}))
	t.Cleanup(old.Close)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{{
			Config: acctest.ProviderBlock{TrackingURI: old.URL}.String() + serverDataSource,
			ExpectError: acctest.ErrorPattern("the server at " + old.URL + " runs MLflow 3.12.0, which is older than " +
				capability.Oldest().String() + ", the oldest release this provider is tested against"),
		}},
	})
	if asked == 0 {
		t.Error("the stand-in server was never asked")
	}
}

// An address where nothing listens: the error names the request and says
// that no answer came.
func TestAccServerDataSource_unreachable(t *testing.T) {
	if !acctest.Enabled() {
		t.Skip("acceptance tests run with TF_ACC=1; use make testacc")
	}
	// A port only root can bind. The port of a server that was started
	// and closed may belong to the next server a parallel test starts.
	const nothingListens = "http://127.0.0.1:1"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{{
			Config: "provider \"mlflow\" {\n  tracking_uri = \"" + nothingListens + "\"\n  max_retries  = 0\n}\n" +
				serverDataSource,
			ExpectError: acctest.ErrorPattern("GET /version: no answer from the MLflow server: dial tcp 127.0.0.1:1:"),
		}},
	})
}

// A provider block may refer to something Terraform creates in the same
// run. Configuring the provider with a value that is not known yet must not
// fail; it is an error only for what has to be read before the value exists.
func TestAccProvider_valuesKnownAfterApply(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	want := reported(t, target)
	later := fmt.Sprintf(`
resource "terraform_data" "address" {
  input = %q
}

provider "mlflow" {
  tracking_uri = terraform_data.address.output
}
`, target.URL)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				// The data source is read during the plan, before the
				// address exists.
				Config: later + serverDataSource,
				ExpectError: acctest.ErrorPattern(
					"The provider attribute(s) tracking_uri depend on values that are known only after apply"),
			},
			{
				// Told to wait for the address, it is read during apply.
				Config:            later + "data \"mlflow_server\" \"this\" {\n  depends_on = [terraform_data.address]\n}\n",
				ConfigStateChecks: serverIs(want),
			},
		},
	})
}
