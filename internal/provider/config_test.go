package provider

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// model builds a provider block from strings; attributes left out are null.
func model(values map[string]string) providerModel {
	value := func(name string) types.String {
		if text, ok := values[name]; ok {
			return types.StringValue(text)
		}
		return types.StringNull()
	}
	return providerModel{
		TrackingURI:        value("tracking_uri"),
		Username:           value("username"),
		Password:           value("password"),
		Token:              value("token"),
		Workspace:          value("workspace"),
		Headers:            types.MapNull(types.StringType),
		CACertFile:         value("ca_cert_file"),
		ClientCertFile:     value("client_cert_file"),
		ClientKeyFile:      value("client_key_file"),
		InsecureSkipVerify: types.BoolNull(),
		RequestTimeout:     value("request_timeout"),
		MaxRetries:         types.Int64Null(),
	}
}

// printed renders diagnostics the way Terraform shows them: the summary,
// then the detail.
func printed(diags diag.Diagnostics) string {
	lines := make([]string, 0, len(diags))
	for _, diagnostic := range diags {
		lines = append(lines, diagnostic.Summary()+": "+diagnostic.Detail())
	}
	return strings.Join(lines, "\n")
}

func getenv(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestResolve(t *testing.T) {
	t.Parallel()
	defaults := func(edit func(*client.Config)) client.Config {
		cfg := client.Config{TrackingURI: "http://conf", RequestTimeout: 30 * time.Second, MaxRetries: 4}
		edit(&cfg)
		return cfg
	}
	tests := []struct {
		name    string
		config  map[string]string
		env     map[string]string
		edit    func(*providerModel)
		want    client.Config
		wantErr string
	}{
		{
			name:   "the address alone, with the defaults",
			config: map[string]string{"tracking_uri": "http://conf"},
			want:   defaults(func(*client.Config) {}),
		},
		{
			name: "everything from the environment",
			env: map[string]string{
				envTrackingURI: "http://env", envUsername: "env-user", envPassword: "env-pass", envWorkspace: "env-ws",
				envCACert: "env-ca.pem", envClientCert: "env-cert.pem", envInsecureTLS: "true",
			},
			want: client.Config{
				TrackingURI: "http://env", Username: "env-user", Password: "env-pass", Workspace: "env-ws",
				CACertFile: "env-ca.pem", ClientCertFile: "env-cert.pem", InsecureSkipVerify: true,
				RequestTimeout: 30 * time.Second, MaxRetries: 4,
			},
		},
		{
			name: "the configuration wins over the environment, attribute by attribute",
			config: map[string]string{
				"tracking_uri": "http://conf", "username": "conf-user", "password": "conf-pass", "workspace": "conf-ws",
				"ca_cert_file": "conf-ca.pem", "client_cert_file": "conf-cert.pem", "client_key_file": "conf-key.pem",
				"request_timeout": "2m",
			},
			env: map[string]string{
				envTrackingURI: "http://env", envUsername: "env-user", envPassword: "env-pass", envWorkspace: "env-ws",
				envCACert: "env-ca.pem", envClientCert: "env-cert.pem", envInsecureTLS: "true", envToken: "env-token",
			},
			edit: func(m *providerModel) {
				m.InsecureSkipVerify = types.BoolValue(false)
				m.MaxRetries = types.Int64Value(0)
				m.Headers = types.MapValueMust(types.StringType, map[string]attr.Value{"X-Key": types.StringValue("k")})
			},
			want: client.Config{
				TrackingURI: "http://conf", Username: "conf-user", Password: "conf-pass", Workspace: "conf-ws",
				CACertFile: "conf-ca.pem", ClientCertFile: "conf-cert.pem", ClientKeyFile: "conf-key.pem",
				Headers: map[string]string{"X-Key": "k"}, RequestTimeout: 2 * time.Minute, MaxRetries: 0,
			},
		},
		{
			name:   "configured user and password, a token in the environment: Basic",
			config: map[string]string{"tracking_uri": "http://conf", "username": "u", "password": "p"},
			env:    map[string]string{envToken: "env-token"},
			want:   defaults(func(c *client.Config) { c.Username, c.Password = "u", "p" }),
		},
		{
			name:   "a configured token, a user in the environment: the token",
			config: map[string]string{"tracking_uri": "http://conf", "token": "conf-token"},
			env:    map[string]string{envUsername: "env-user", envPassword: "env-pass"},
			want:   defaults(func(c *client.Config) { c.Token = "conf-token" }),
		},
		{
			name:   "user, password and token in the environment: Basic, as in MLflow's client",
			config: map[string]string{"tracking_uri": "http://conf"},
			env:    map[string]string{envUsername: "env-user", envPassword: "env-pass", envToken: "env-token"},
			want:   defaults(func(c *client.Config) { c.Username, c.Password = "env-user", "env-pass" }),
		},
		{
			name:   "only a token in the environment",
			config: map[string]string{"tracking_uri": "http://conf"},
			env:    map[string]string{envToken: "env-token"},
			want:   defaults(func(c *client.Config) { c.Token = "env-token" }),
		},
		{
			name:   "half a pair and a token in the environment: the token, as in MLflow's client",
			config: map[string]string{"tracking_uri": "http://conf"},
			env:    map[string]string{envUsername: "env-user", envToken: "env-token"},
			want:   defaults(func(c *client.Config) { c.Token = "env-token" }),
		},
		{
			name:   "the user configured, the password from the environment",
			config: map[string]string{"tracking_uri": "http://conf", "username": "conf-user"},
			env:    map[string]string{envPassword: "env-pass", envUsername: "env-user"},
			want:   defaults(func(c *client.Config) { c.Username, c.Password = "conf-user", "env-pass" }),
		},
		{
			name:   "the password configured, the user from the environment",
			config: map[string]string{"tracking_uri": "http://conf", "password": "conf-pass"},
			env:    map[string]string{envUsername: "env-user"},
			want:   defaults(func(c *client.Config) { c.Username, c.Password = "env-user", "conf-pass" }),
		},
		{
			name:    "a user and no password anywhere",
			config:  map[string]string{"tracking_uri": "http://conf", "username": "conf-user"},
			wantErr: "Incomplete credentials: username and password must be set together, and password is missing",
		},
		{
			name:    "only a user in the environment",
			config:  map[string]string{"tracking_uri": "http://conf"},
			env:     map[string]string{envUsername: "env-user"},
			wantErr: "Incomplete credentials: username and password must be set together, and password is missing",
		},
		{
			name:    "only a password in the environment",
			config:  map[string]string{"tracking_uri": "http://conf"},
			env:     map[string]string{envPassword: "env-pass"},
			wantErr: "and username is missing. Set it in the provider block or with the MLFLOW_TRACKING_USERNAME",
		},
		{
			name:    "no address",
			env:     map[string]string{envUsername: "u", envPassword: "p"},
			wantErr: "Missing tracking URI",
		},
		{
			name:   "the TLS switch in capitals",
			config: map[string]string{"tracking_uri": "http://conf"},
			env:    map[string]string{envInsecureTLS: "TRUE"},
			want:   defaults(func(c *client.Config) { c.InsecureSkipVerify = true }),
		},
		{
			name:   "the TLS switch as a digit",
			config: map[string]string{"tracking_uri": "http://conf"},
			env:    map[string]string{envInsecureTLS: "1"},
			want:   defaults(func(c *client.Config) { c.InsecureSkipVerify = true }),
		},
		{
			name:   "the TLS switch off in the environment",
			config: map[string]string{"tracking_uri": "http://conf"},
			env:    map[string]string{envInsecureTLS: "False"},
			want:   defaults(func(*client.Config) {}),
		},
		{
			name:   "the TLS switch off as a digit",
			config: map[string]string{"tracking_uri": "http://conf"},
			env:    map[string]string{envInsecureTLS: "0"},
			want:   defaults(func(*client.Config) {}),
		},
		{
			name:   "the TLS switch on in the configuration, off in the environment",
			config: map[string]string{"tracking_uri": "http://conf"},
			env:    map[string]string{envInsecureTLS: "false"},
			edit:   func(m *providerModel) { m.InsecureSkipVerify = types.BoolValue(true) },
			want:   defaults(func(c *client.Config) { c.InsecureSkipVerify = true }),
		},
		{
			name:    "the TLS switch misspelt",
			config:  map[string]string{"tracking_uri": "http://conf"},
			env:     map[string]string{envInsecureTLS: "on"},
			wantErr: `MLFLOW_TRACKING_INSECURE_TLS must be true or false, got "on".`,
		},
		{
			name:    "a timeout that slipped past validation",
			config:  map[string]string{"tracking_uri": "http://conf", "request_timeout": "soon"},
			wantErr: "Invalid duration",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			block := model(tc.config)
			if tc.edit != nil {
				tc.edit(&block)
			}
			got, pending, diags := resolve(t.Context(), block, getenv(tc.env))
			if len(pending) != 0 {
				t.Errorf("pending = %v, want none: every value is known", pending)
			}
			if tc.wantErr != "" {
				if text := printed(diags); !strings.Contains(text, tc.wantErr) {
					t.Fatalf("diagnostics = %s\nwant one with %q", text, tc.wantErr)
				}
				return
			}
			if diags.HasError() {
				t.Fatalf("resolve() = %v", diags)
			}
			if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", tc.want) {
				t.Errorf("resolve() =\n  %+v\nwant\n  %+v", got, tc.want)
			}
		})
	}
}

// TestResolveToleratesUnknownValues: a value that is not known yet is
// reported by name and nothing is judged, not even a missing address.
func TestResolveToleratesUnknownValues(t *testing.T) {
	t.Parallel()
	text := types.StringUnknown()
	tests := []struct {
		name string
		edit func(*providerModel)
		want []string
	}{
		{name: "tracking_uri", edit: func(m *providerModel) { m.TrackingURI = text }, want: []string{"tracking_uri"}},
		{name: "username", edit: func(m *providerModel) { m.Username = text }, want: []string{"username"}},
		{name: "password", edit: func(m *providerModel) { m.Password = text }, want: []string{"password"}},
		{name: "token", edit: func(m *providerModel) { m.Token = text }, want: []string{"token"}},
		{name: "workspace", edit: func(m *providerModel) { m.Workspace = text }, want: []string{"workspace"}},
		{name: "ca_cert_file", edit: func(m *providerModel) { m.CACertFile = text }, want: []string{"ca_cert_file"}},
		{name: "client_cert_file", edit: func(m *providerModel) { m.ClientCertFile = text }, want: []string{"client_cert_file"}},
		{name: "client_key_file", edit: func(m *providerModel) { m.ClientKeyFile = text }, want: []string{"client_key_file"}},
		{name: "request_timeout", edit: func(m *providerModel) { m.RequestTimeout = text }, want: []string{"request_timeout"}},
		{name: "max_retries", edit: func(m *providerModel) { m.MaxRetries = types.Int64Unknown() }, want: []string{"max_retries"}},
		{
			name: "insecure_skip_verify", edit: func(m *providerModel) { m.InsecureSkipVerify = types.BoolUnknown() },
			want: []string{"insecure_skip_verify"},
		},
		{name: "headers", edit: func(m *providerModel) { m.Headers = types.MapUnknown(types.StringType) }, want: []string{"headers"}},
		{
			name: "one header", edit: func(m *providerModel) {
				m.Headers = types.MapValueMust(types.StringType, map[string]attr.Value{
					"X-Known": types.StringValue("k"), "X-Later": types.StringUnknown(),
				})
			},
			want: []string{"headers"},
		},
		{
			name: "several", edit: func(m *providerModel) { m.TrackingURI, m.Password = text, text },
			want: []string{"tracking_uri", "password"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// A user without a password and no address: both would be
			// errors if anything were judged.
			block := model(map[string]string{"username": "ada"})
			tc.edit(&block)
			cfg, pending, diags := resolve(t.Context(), block, getenv(nil))
			if diags.HasError() {
				t.Fatalf("resolve() = %v; an unknown value must not be an error", diags)
			}
			if fmt.Sprint(pending) != fmt.Sprint(tc.want) {
				t.Errorf("pending = %v, want %v", pending, tc.want)
			}
			if fmt.Sprintf("%+v", cfg) != fmt.Sprintf("%+v", client.Config{}) {
				t.Errorf("resolve() returned a configuration built from half-known values: %+v", cfg)
			}
		})
	}
}

func TestValidateModel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		config map[string]string
		edit   func(*providerModel)
		want   []string
	}{
		{name: "nothing", config: nil},
		{name: "Basic", config: map[string]string{"username": "u", "password": "p"}},
		{name: "a token", config: map[string]string{"token": "t"}},
		{
			name: "a token and a user", config: map[string]string{"token": "t", "username": "u"},
			want: []string{"token cannot be set together with username"},
		},
		{
			name: "a token and a password", config: map[string]string{"token": "t", "password": "p"},
			want: []string{"token cannot be set together with password"},
		},
		{
			name: "a token and both", config: map[string]string{"token": "t", "username": "u", "password": "p"},
			want: []string{"token cannot be set together with username", "token cannot be set together with password"},
		},
		{
			name: "an unknown token", config: map[string]string{"username": "u"},
			edit: func(m *providerModel) { m.Token = types.StringUnknown() },
		},
		{
			name: "an unknown user", config: map[string]string{"token": "t"},
			edit: func(m *providerModel) { m.Username = types.StringUnknown() },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			block := model(tc.config)
			if tc.edit != nil {
				tc.edit(&block)
			}
			diags := validateModel(block)
			if diags.ErrorsCount() != len(tc.want) {
				t.Fatalf("validateModel() = %v, want %d errors", diags, len(tc.want))
			}
			for _, want := range tc.want {
				if !strings.Contains(printed(diags), want) {
					t.Errorf("validateModel() = %v, want an error with %q", diags, want)
				}
			}
		})
	}
}

func TestProviderDataWithoutAClient(t *testing.T) {
	t.Parallel()
	var nothing *providerData
	if _, diags := nothing.mlflow(); !diags.HasError() {
		t.Error("a data source without provider data must report it")
	}
	waiting := &providerData{pending: []string{"tracking_uri", "token"}}
	_, diags := waiting.mlflow()
	if text := printed(diags); !strings.Contains(text, "tracking_uri, token") {
		t.Errorf("mlflow() = %s, want the names of the attributes that are not known", text)
	}
}

// server is where every data source and resource starts: no client, a
// server that cannot be identified and a server that lacks what the feature
// needs each end there, with their own sentence.
func TestProviderDataServer(t *testing.T) {
	clearEnvironment(t)
	connect := func(t *testing.T, standIn *standIn) *providerData {
		t.Helper()
		mlflow, err := client.New(client.Config{TrackingURI: standIn.start(t)})
		if err != nil {
			t.Fatal(err)
		}
		return &providerData{client: mlflow}
	}
	database := `{"store_type":"SqlStore","workspaces_enabled":true}`
	tests := []struct {
		name    string
		data    func(t *testing.T) *providerData
		feature capability.Feature
		want    capability.ServerInfo
		wantErr string // empty: the client and what the server is
	}{
		{
			name:    "experiments on a server that keeps its data in files",
			data:    func(t *testing.T) *providerData { return connect(t, &standIn{version: "3.18.1"}) },
			feature: capability.Tracking,
			want:    capability.ServerInfo{Version: capability.Newest(), StoreType: "FileStore"},
		},
		{
			name: "registered models on a database",
			data: func(t *testing.T) *providerData {
				return connect(t, &standIn{version: "3.18.1", serverInfo: database})
			},
			feature: capability.Registry,
			want: capability.ServerInfo{
				Version: capability.Newest(), StoreType: "SqlStore", WorkspacesEnabled: true, GatewayEnabled: true,
			},
		},
		{
			name:    "registered models on a server that keeps its data in files",
			data:    func(t *testing.T) *providerData { return connect(t, &standIn{version: "3.18.1"}) },
			feature: capability.Registry,
			wantErr: "The MLflow server does not support this: Registered models and aliases: a database as the " +
				"backend store is needed; this server reports FileStore",
		},
		{
			// The compatibility guide says so: neither refused nor warned of.
			name: "a server newer than the newest tested release",
			data: func(t *testing.T) *providerData {
				return connect(t, &standIn{version: "99.0.0", serverInfo: database})
			},
			feature: capability.WebhookClearing,
			want: capability.ServerInfo{
				Version: capability.Version{Major: 99}, StoreType: "SqlStore", WorkspacesEnabled: true, GatewayEnabled: true,
			},
		},
		{
			name:    "a server that is too old",
			data:    func(t *testing.T) *providerData { return connect(t, &standIn{version: "3.13.0"}) },
			feature: capability.Tracking,
			wantErr: "Cannot identify the MLflow server: the server at",
		},
		{
			name:    "a feature the table does not have",
			data:    func(t *testing.T) *providerData { return connect(t, &standIn{version: "3.18.1"}) },
			feature: capability.Feature("prompts"),
			wantErr: `The MLflow server does not support this: "prompts" is not a feature this provider knows`,
		},
		{
			name:    "a provider block that waits for values",
			data:    func(*testing.T) *providerData { return &providerData{pending: []string{"tracking_uri"}} },
			feature: capability.Tracking,
			wantErr: "Provider configuration not known yet",
		},
		{
			name:    "no provider data",
			data:    func(*testing.T) *providerData { return nil },
			feature: capability.Tracking,
			wantErr: "Provider not configured",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := tc.data(t)
			mlflow, info, diags := data.server(t.Context(), tc.feature)
			if tc.wantErr != "" {
				if got := printed(diags); !strings.Contains(got, tc.wantErr) {
					t.Errorf("server() = %s, want an error with %q", got, tc.wantErr)
				}
				if mlflow != nil {
					t.Error("server() returns a client together with an error")
				}
				return
			}
			if len(diags) != 0 || mlflow != data.client || info != tc.want {
				t.Errorf("server() = %p, %+v, %s; want the client %p and %+v", mlflow, info, printed(diags), data.client, tc.want)
			}
		})
	}
	if (&providerData{}).configured() || (*providerData)(nil).configured() {
		t.Error("provider data without a client must not count as configured")
	}
	if !connect(t, &standIn{version: "3.18.1"}).configured() {
		t.Error("provider data with a client must count as configured")
	}
}

// A provider knows the roles and the workspaces it deleted from the moment
// each was written down, and no other provider does: each is configured for
// one run of a CLI. A role is known by its id, and every role of a
// workspace that was deleted by the name of that workspace. Resources ask
// before the provider is configured, too.
func TestProviderDataKnowsWhatItDeleted(t *testing.T) {
	t.Parallel()
	data, other := &providerData{}, &providerData{}
	role, elsewhere := types.Int64Value(3), types.Int64Value(4)
	in, kept := types.StringValue("team-a"), types.StringValue("team-b")
	if data.deletedRole(role, in) {
		t.Error("a provider that deleted nothing deleted the role 3 of the workspace team-a")
	}
	data.roleDeleted(3)
	if !data.deletedRole(role, in) || !data.deletedRole(role, types.StringNull()) || data.deletedRole(elsewhere, in) {
		t.Error("after the role 3 was written down, it is not the one role that the provider deleted")
	}
	data.workspaceDeleted("team-b")
	if !data.deletedRole(elsewhere, kept) || data.deletedRole(elsewhere, in) || data.deletedRole(elsewhere, types.StringNull()) {
		t.Error("after the workspace team-b was written down, its roles are not the ones that went with it")
	}
	// A state that names no workspace for its role names none that was
	// deleted, also when a workspace without a name was written down.
	data.workspaceDeleted("")
	if data.deletedRole(elsewhere, types.StringNull()) || data.deletedRole(elsewhere, types.StringUnknown()) {
		t.Error("a role whose workspace the state does not name went with a workspace")
	}
	if other.deletedRole(role, in) || other.deletedRole(elsewhere, kept) {
		t.Error("another provider deleted what this one wrote down")
	}
	var none *providerData
	none.roleDeleted(3)
	none.workspaceDeleted("team-b")
	if none.deletedRole(role, kept) {
		t.Error("a provider that is not configured deleted a role")
	}
}

func TestProviderDataFrom(t *testing.T) {
	t.Parallel()
	data := &providerData{}
	tests := []struct {
		name      string
		handed    any
		want      *providerData
		wantError bool
	}{
		{name: "before the provider is configured", handed: nil},
		{name: "what Configure hands over", handed: data, want: data},
		{name: "something else", handed: "a string", wantError: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var diags diag.Diagnostics
			got := providerDataFrom(tc.handed, &diags)
			if got != tc.want || diags.HasError() != tc.wantError {
				t.Errorf("providerDataFrom() = %v, error: %t; want %v, error: %t",
					got, diags.HasError(), tc.want, tc.wantError)
			}
		})
	}
}
