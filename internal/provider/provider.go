// Package provider is the Terraform side of the provider: schemas, the
// provider configuration and the data sources and resources. Everything it
// knows about MLflow's API it asks from internal/client.
package provider

import (
	"context"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// Interfaces the provider must satisfy; a missing method is a build error
// here instead of a surprise when Terraform calls it.
var (
	_ provider.Provider                   = (*mlflowProvider)(nil)
	_ provider.ProviderWithValidateConfig = (*mlflowProvider)(nil)
)

// Address is where the registries publish the provider. The plugin server
// announces it, and a test holds the examples and the docs to it.
const Address = "registry.terraform.io/jamalshahverdiev/mlflow"

type mlflowProvider struct {
	version string
}

// New returns the constructor Terraform's plugin server asks for. The
// version goes into the User-Agent of every request.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &mlflowProvider{version: version}
	}
}

// providerModel is the provider block as the user wrote it.
type providerModel struct {
	TrackingURI        types.String `tfsdk:"tracking_uri"`
	Username           types.String `tfsdk:"username"`
	Password           types.String `tfsdk:"password"`
	Token              types.String `tfsdk:"token"`
	Workspace          types.String `tfsdk:"workspace"`
	Headers            types.Map    `tfsdk:"headers"`
	CACertFile         types.String `tfsdk:"ca_cert_file"`
	ClientCertFile     types.String `tfsdk:"client_cert_file"`
	ClientKeyFile      types.String `tfsdk:"client_key_file"`
	InsecureSkipVerify types.Bool   `tfsdk:"insecure_skip_verify"`
	RequestTimeout     types.String `tfsdk:"request_timeout"`
	MaxRetries         types.Int64  `tfsdk:"max_retries"`
}

func (p *mlflowProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "mlflow"
	resp.Version = p.version
}

func (p *mlflowProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the configuration of an [MLflow](https://mlflow.org) server that you run " +
			"yourself. The provider reads the environment variables of MLflow's own client, so a shell that is " +
			"set up for the `mlflow` command needs no provider configuration at all.",
		Attributes: map[string]schema.Attribute{
			attrTrackingURI: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Address of the MLflow server, such as `https://mlflow.example.com`, including " +
					"the static prefix if the server runs with `--static-prefix`. Must be `http` or `https`. " +
					"Can also be set with the `MLFLOW_TRACKING_URI` environment variable. One of the two is required.",
				Validators: []validator.String{httpURL{}},
			},
			attrUsername: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "User for HTTP Basic authentication, which is what MLflow's basic-auth app " +
					"expects. Needs `password`. Can also be set with the `MLFLOW_TRACKING_USERNAME` environment variable.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrPassword: schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: "Password of `username`. Can also be set with the `MLFLOW_TRACKING_PASSWORD` " +
					"environment variable.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrToken: schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: "Bearer token, sent as `Authorization: Bearer <token>`. MLflow's basic-auth app " +
					"does not accept tokens: use this for a server behind an authenticating proxy or with a custom " +
					"authorization function. Cannot be set together with `username` or `password`. Can also be set " +
					"with the `MLFLOW_TRACKING_TOKEN` environment variable; when the environment holds a user and a " +
					"password as well, those are used, as in MLflow's own client.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrWorkspace: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Workspace the provider works in, on a server started with " +
					"`--enable-workspaces`. Unset, the server uses its default workspace. Setting it for a server " +
					"without workspaces is an error. Can also be set with the `MLFLOW_WORKSPACE` environment variable.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrHeaders: schema.MapAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Sensitive:   true,
				MarkdownDescription: "Extra HTTP headers for every request, for example what an authenticating proxy " +
					"in front of MLflow asks for. A `User-Agent` set here replaces the provider's own. These " +
					"names cannot be set here, because the provider writes them itself: " +
					codeList(client.ReservedHeaders()) + ". The credentials and the workspace come from `username`, " +
					"`password`, `token` and `workspace`.",
				Validators: []validator.Map{
					mapvalidator.KeysAre(
						stringvalidator.LengthAtLeast(1),
						stringvalidator.NoneOfCaseInsensitive(client.ReservedHeaders()...),
					),
				},
			},
			attrCACertFile: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Path to a PEM bundle of certificate authorities to trust instead of the " +
					"system's, for a server with a certificate from a private authority. Can also be set with the " +
					"`MLFLOW_TRACKING_SERVER_CERT_PATH` environment variable.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrClientCertFile: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Path to a PEM client certificate for mutual TLS. Without `client_key_file` the " +
					"same file must also hold the private key, which is the format MLflow's own client reads. " +
					"Can also be set with the `MLFLOW_TRACKING_CLIENT_CERT_PATH` environment variable.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrClientKeyFile: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Path to the PEM private key of `client_cert_file`, when the key is kept in a " +
					"file of its own.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrInsecureSkipVerify: schema.BoolAttribute{
				Optional: true,
				MarkdownDescription: "Skip the verification of the server's TLS certificate. Anyone on the network " +
					"path can then read the credentials; use `ca_cert_file` instead where possible. Can also be set " +
					"with the `MLFLOW_TRACKING_INSECURE_TLS` environment variable (`true` or `false`).",
			},
			attrRequestTimeout: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Time limit for one attempt of one request, as a duration such as `30s` or " +
					"`2m`. Defaults to `30s`.",
				Validators: []validator.String{positiveDuration{}},
			},
			attrMaxRetries: schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: "How often a request is sent again after a failure that may pass. Defaults " +
					"to `4`; `0` switches retries off. Reads are repeated after connection errors, timeouts and " +
					"the statuses 429, 502, 503 and 504. Writes are repeated after 429, which says that the " +
					"request was turned away. No other failure proves that the server did not apply a write, so " +
					"a request that creates an object is never sent twice. A write that leaves the server the " +
					"same when it arrives twice, such as a delete, is also repeated when MLflow itself answers " +
					"503.",
				Validators: []validator.Int64{int64validator.Between(0, maxRetriesLimit)},
			},
		},
	}
}

// codeList renders names as Markdown code, joined for a sentence.
func codeList(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = "`" + name + "`"
	}
	return strings.Join(quoted, ", ")
}

// maxRetriesLimit keeps a typo from turning one failing request into
// minutes of waiting: the backoff reaches its cap of ten seconds after five
// retries.
const maxRetriesLimit = 10

// ValidateConfig checks what can be checked without the environment and
// without the server, so that `terraform validate` finds it offline.
func (p *mlflowProvider) ValidateConfig(
	ctx context.Context, req provider.ValidateConfigRequest, resp *provider.ValidateConfigResponse,
) {
	var model providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(validateModel(model)...)
}

// Configure builds the client. It reads files and the environment and
// never contacts the server: the first data source or resource does.
func (p *mlflowProvider) Configure(
	ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse,
) {
	var model providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cfg, pending, diags := resolve(ctx, model, os.Getenv)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	data := &providerData{pending: pending}
	if len(pending) == 0 {
		cfg.ProviderVersion = p.version
		mlflow, err := client.New(cfg)
		if err != nil {
			resp.Diagnostics.AddError("Invalid provider configuration", err.Error())
			return
		}
		data.client = mlflow
	}
	resp.DataSourceData = data
	resp.ResourceData = data
}

func (p *mlflowProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		newExperimentDataSource,
		newGatewayEndpointDataSource,
		newGatewayModelDefinitionDataSource,
		newGatewaySecretDataSource,
		newRegisteredModelDataSource,
		newRoleDataSource,
		newServerDataSource,
		newUserDataSource,
		newWorkspaceDataSource,
		newWorkspacesDataSource,
	}
}

func (p *mlflowProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		newExperimentResource,
		newGatewayBudgetPolicyResource,
		newGatewayEndpointResource,
		newGatewayModelDefinitionResource,
		newGatewaySecretResource,
		newRegisteredModelAliasResource,
		newRegisteredModelResource,
		newRoleAssignmentResource,
		newRolePermissionResource,
		newRoleResource,
		newUserPermissionResource,
		newUserResource,
		newWebhookResource,
		newWorkspaceResource,
	}
}
