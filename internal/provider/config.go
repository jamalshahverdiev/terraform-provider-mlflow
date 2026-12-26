package provider

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// The attributes of the provider block.
const (
	attrTrackingURI        = "tracking_uri"
	attrUsername           = "username"
	attrPassword           = "password"
	attrToken              = "token"
	attrWorkspace          = "workspace"
	attrHeaders            = "headers"
	attrCACertFile         = "ca_cert_file"
	attrClientCertFile     = "client_cert_file"
	attrClientKeyFile      = "client_key_file"
	attrInsecureSkipVerify = "insecure_skip_verify"
	attrRequestTimeout     = "request_timeout"
	attrMaxRetries         = "max_retries"
)

// The environment variables of MLflow's own client that the provider reads
// when the attribute is not in the configuration.
const (
	envTrackingURI = "MLFLOW_TRACKING_URI"
	envUsername    = "MLFLOW_TRACKING_USERNAME"
	envPassword    = "MLFLOW_TRACKING_PASSWORD"
	envToken       = "MLFLOW_TRACKING_TOKEN"
	envWorkspace   = "MLFLOW_WORKSPACE"
	envCACert      = "MLFLOW_TRACKING_SERVER_CERT_PATH"
	envClientCert  = "MLFLOW_TRACKING_CLIENT_CERT_PATH"
	envInsecureTLS = "MLFLOW_TRACKING_INSECURE_TLS"
)

// EnvironmentVariables returns, by provider attribute, the environment
// variable that stands in for it. The test that holds the docs to the code
// reads it.
func EnvironmentVariables() map[string]string {
	return map[string]string{
		attrTrackingURI:        envTrackingURI,
		attrUsername:           envUsername,
		attrPassword:           envPassword,
		attrToken:              envToken,
		attrWorkspace:          envWorkspace,
		attrCACertFile:         envCACert,
		attrClientCertFile:     envClientCert,
		attrInsecureSkipVerify: envInsecureTLS,
	}
}

// validateModel holds the rules between attributes of the configuration
// alone. A value Terraform does not know yet is not judged.
func validateModel(model providerModel) diag.Diagnostics {
	var diags diag.Diagnostics
	if !isSet(model.Token) {
		return diags
	}
	for name, basic := range map[string]types.String{attrUsername: model.Username, attrPassword: model.Password} {
		if isSet(basic) {
			diags.AddAttributeError(path.Root(attrToken), "Conflicting credentials",
				fmt.Sprintf("token cannot be set together with %s: the provider sends either a Bearer token or "+
					"HTTP Basic credentials, never both.", name))
		}
	}
	return diags
}

func isSet(value types.String) bool {
	return !value.IsNull() && !value.IsUnknown() && value.ValueString() != ""
}

// resolver merges the configuration with the environment, attribute by
// attribute, and remembers which values Terraform does not know yet.
type resolver struct {
	getenv  func(string) string
	pending []string
}

// text returns the configured value, or the environment's when the
// configuration has none. An unknown value is noted and read as empty.
func (r *resolver) text(name string, value types.String, env string) string {
	if value.IsUnknown() {
		r.pending = append(r.pending, name)
		return ""
	}
	if configured := value.ValueString(); configured != "" || env == "" {
		return configured
	}
	return r.getenv(env)
}

// resolve turns the provider block and the environment into the client's
// configuration. The configuration wins over the environment. When a value
// is not known yet, which happens while Terraform plans a provider block
// that refers to resources it has still to create, resolve reports the
// attribute names and checks nothing: the provider then fails only if
// something uses it before the values are known.
func resolve(ctx context.Context, model providerModel, getenv func(string) string) (
	client.Config, []string, diag.Diagnostics,
) {
	var diags diag.Diagnostics
	r := &resolver{getenv: getenv}
	cfg := client.Config{
		TrackingURI:    r.text(attrTrackingURI, model.TrackingURI, envTrackingURI),
		Workspace:      r.text(attrWorkspace, model.Workspace, envWorkspace),
		CACertFile:     r.text(attrCACertFile, model.CACertFile, envCACert),
		ClientCertFile: r.text(attrClientCertFile, model.ClientCertFile, envClientCert),
		ClientKeyFile:  r.text(attrClientKeyFile, model.ClientKeyFile, ""),
		RequestTimeout: client.DefaultRequestTimeout,
		MaxRetries:     client.DefaultMaxRetries,
	}
	cfg.Username, cfg.Password, cfg.Token = r.credentials(model)
	cfg.Headers = r.headers(ctx, model.Headers, &diags)
	cfg.InsecureSkipVerify = r.insecure(model.InsecureSkipVerify, &diags)

	if timeout := r.text(attrRequestTimeout, model.RequestTimeout, ""); timeout != "" {
		parsed, err := time.ParseDuration(timeout)
		if err != nil {
			diags.AddAttributeError(path.Root(attrRequestTimeout), "Invalid duration", err.Error())
		}
		cfg.RequestTimeout = parsed
	}
	switch {
	case model.MaxRetries.IsUnknown():
		r.pending = append(r.pending, attrMaxRetries)
	case !model.MaxRetries.IsNull():
		cfg.MaxRetries = int(model.MaxRetries.ValueInt64())
	}

	if len(r.pending) > 0 || diags.HasError() {
		return client.Config{}, r.pending, diags
	}
	if cfg.TrackingURI == "" {
		diags.AddAttributeError(path.Root(attrTrackingURI), "Missing tracking URI",
			"Set tracking_uri in the provider block or the "+envTrackingURI+" environment variable to the address "+
				"of the MLflow server.")
	}
	if (cfg.Username == "") != (cfg.Password == "") {
		missing, variable := attrPassword, envPassword
		if cfg.Username == "" {
			missing, variable = attrUsername, envUsername
		}
		diags.AddAttributeError(path.Root(missing), "Incomplete credentials",
			fmt.Sprintf("username and password must be set together, and %s is missing. Set it in the provider "+
				"block or with the %s environment variable.", missing, variable))
	}
	return cfg, nil, diags
}

// credentials picks one way to authenticate. What the configuration says
// wins as a whole over the environment: a token in the provider block is
// not overruled by a user left in the shell. Inside the environment, user
// and password win over a token, as in MLflow's own client.
func (r *resolver) credentials(model providerModel) (username, password, token string) {
	username = r.text(attrUsername, model.Username, "")
	password = r.text(attrPassword, model.Password, "")
	token = r.text(attrToken, model.Token, "")
	envUser, envPass := r.getenv(envUsername), r.getenv(envPassword)
	switch {
	case username != "" || password != "":
		// One half may come from the environment: the user in the
		// configuration and the password from a secret store.
		if username == "" {
			username = envUser
		}
		if password == "" {
			password = envPass
		}
		return username, password, ""
	case token != "":
		return "", "", token
	case envUser != "" && envPass != "":
		return envUser, envPass, ""
	case r.getenv(envToken) != "":
		return "", "", r.getenv(envToken)
	default:
		// At most one half of a pair: resolve reports it.
		return envUser, envPass, ""
	}
}

func (r *resolver) headers(ctx context.Context, value types.Map, diags *diag.Diagnostics) map[string]string {
	if value.IsNull() {
		return nil
	}
	if value.IsUnknown() || anyUnknown(value.Elements()) {
		r.pending = append(r.pending, attrHeaders)
		return nil
	}
	headers := map[string]string{}
	diags.Append(value.ElementsAs(ctx, &headers, false)...)
	return headers
}

func anyUnknown(elements map[string]attr.Value) bool {
	for _, element := range elements {
		if element.IsUnknown() {
			return true
		}
	}
	return false
}

// insecure reads the switch from the configuration or, in the spellings
// MLflow's own client accepts, from the environment.
func (r *resolver) insecure(value types.Bool, diags *diag.Diagnostics) bool {
	switch {
	case value.IsUnknown():
		r.pending = append(r.pending, attrInsecureSkipVerify)
		return false
	case !value.IsNull():
		return value.ValueBool()
	}
	switch text := r.getenv(envInsecureTLS); strings.ToLower(text) {
	case "", "false", "0":
		return false
	case "true", "1":
		return true
	default:
		diags.AddAttributeError(path.Root(attrInsecureSkipVerify), "Invalid environment variable",
			fmt.Sprintf("%s must be true or false, got %q.", envInsecureTLS, text))
		return false
	}
}

// providerData is what Configure hands to every data source and resource.
type providerData struct {
	client *client.Client
	// pending names the provider attributes whose values were not known
	// when the provider was configured. There is no client then.
	pending []string
	// deletedRoles and deletedWorkspaces are the ids of the roles and the
	// names of the workspaces that this provider deleted since it was
	// configured: see deletedRole.
	deletedRoles, deletedWorkspaces sync.Map
}

// roleDeleted writes down that the role which a state named by an id is
// gone, by a destroy of this provider.
func (d *providerData) roleDeleted(id int64) {
	if d != nil {
		d.deletedRoles.Store(id, struct{}{})
	}
}

// workspaceDeleted writes down that a workspace is gone, by a destroy of
// this provider. The server deletes a workspace with every role in it.
func (d *providerData) workspaceDeleted(name string) {
	if d != nil {
		d.deletedWorkspaces.Store(name, struct{}{})
	}
}

// deletedRole reports whether the role that a state names by an id, in a
// workspace, is one that this provider deleted since it was configured: by
// the destroy of the role, or by that of its workspace. A CLI configures a
// provider once for an apply, so such a role went during this apply, and
// whatever the server has under the id now is another role.
//
// The id does not say so on a server whose database is SQLite, which gives
// the id of the role that was deleted last to the next one. A role that an
// apply replaces comes back under the id it had, two that it replaces can
// come back under each other's, and the roles that the server makes for a
// workspace come back under the ids of those of the workspace that the
// apply replaced. The server deleted the permissions and the assignments of
// the old role with it. A resource that takes its role_id from the new one
// has the id of its state again, to both CLIs there is nothing to change
// then, and neither asks the provider to apply anything: the state would go
// on saying that the role has the permission, and that the user holds the
// role. And under an id that went to another role of the apply, a move
// would take away from that role what another resource of the same apply
// has just given it.
func (d *providerData) deletedRole(id types.Int64, workspace types.String) bool {
	if d == nil {
		return false
	}
	_, role := d.deletedRoles.Load(id.ValueInt64())
	_, all := d.deletedWorkspaces.Load(workspace.ValueString())
	return role || all && isSet(workspace)
}

// mlflow returns the client, or says why there is none.
func (d *providerData) mlflow() (*client.Client, diag.Diagnostics) {
	var diags diag.Diagnostics
	switch {
	case d == nil:
		diags.AddError("Provider not configured",
			"The provider was not configured before this call. This is a bug in the provider; please report it.")
		return nil, diags
	case len(d.pending) > 0:
		diags.AddError("Provider configuration not known yet",
			fmt.Sprintf("The provider attribute(s) %s depend on values that are known only after apply, and "+
				"this object has to be read before that. Create what the provider block refers to first, for "+
				"example with a separate configuration or with -target.", strings.Join(d.pending, ", ")))
		return nil, diags
	}
	return d.client, diags
}

// configured reports whether there is a client to ask. While Terraform
// plans a provider block whose values are not known yet there is none, and
// a plan has to leave open what only the server can tell.
func (d *providerData) configured() bool {
	return d != nil && d.client != nil
}

// unanswered returns the failure when the server cannot be asked what it
// is at this moment, for a reason that says nothing about it: no answer,
// or the answer of a busy server or of a proxy that did not reach it. It
// returns nil when the server answered, also with a refusal, which server
// reports. It needs a client: ask configured first.
func (d *providerData) unanswered(ctx context.Context) error {
	if _, err := d.client.Server(ctx); client.IsPassing(err) {
		return err
	}
	return nil
}

// server returns the client together with what the server is, after
// checking that the server has what a feature needs. Every data source and
// resource starts its work here, so no call is sent to a server that
// cannot answer it.
func (d *providerData) server(
	ctx context.Context, feature capability.Feature,
) (*client.Client, capability.ServerInfo, diag.Diagnostics) {
	mlflow, diags := d.mlflow()
	if diags.HasError() {
		return nil, capability.ServerInfo{}, diags
	}
	info, err := mlflow.Server(ctx)
	if err != nil {
		diags.AddError("Cannot identify the MLflow server", err.Error())
		return nil, info, diags
	}
	if err := capability.Check(info, feature); err != nil {
		diags.AddError("The MLflow server does not support this", err.Error())
		return nil, info, diags
	}
	return mlflow, info, diags
}

// providerDataFrom reads what Configure handed over. Terraform calls the
// Configure of a data source or resource also before the provider's own,
// with nothing; that is not an error.
func providerDataFrom(handedOver any, diags *diag.Diagnostics) *providerData {
	if handedOver == nil {
		return nil
	}
	data, ok := handedOver.(*providerData)
	if !ok {
		diags.AddError("Unexpected provider data",
			fmt.Sprintf("Expected *providerData, got %T. This is a bug in the provider; please report it.", handedOver))
	}
	return data
}
