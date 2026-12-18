package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

var (
	_ datasource.DataSourceWithConfigure        = (*gatewaySecretDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*gatewaySecretDataSource)(nil)
)

type gatewaySecretDataSource struct {
	data *providerData
}

func newGatewaySecretDataSource() datasource.DataSource {
	return &gatewaySecretDataSource{}
}

// gatewaySecretDataModel is what the data source says of a secret: what the
// resource has in its state, without the two attributes of the value that a
// configuration writes.
type gatewaySecretDataModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	Workspace       types.String `tfsdk:"workspace"`
	LLMProvider     types.String `tfsdk:"llm_provider"`
	AuthConfig      types.Map    `tfsdk:"auth_config"`
	SecretValueKeys types.Set    `tfsdk:"secret_value_keys"`
	CreatedAt       types.Int64  `tfsdk:"created_at"`
}

func (d *gatewaySecretDataSource) Metadata(
	_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_gateway_secret"
}

func (d *gatewaySecretDataSource) Schema(
	_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An existing secret of MLflow's AI Gateway, looked up by its id or by its name. " +
			"Exactly one of `id` and `name` has to be set. Nothing of its value is read: the server never returns " +
			"the value, and what it shows in its place is most of a short one.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The id to look up, `s-` and 32 hexadecimal digits. Set by the lookup when the " +
					"secret is found by `name`.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrName: schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The name to look up, exactly as the secret has it: names are case-sensitive. " +
					"Set by the lookup when the secret is found by `id`.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrWorkspace: dataWorkspaceAttribute(),
			attrLLMProvider: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Provider the secret is for, such as `openai`; null when it has none. It is the " +
					"`provider` of MLflow's API.",
			},
			attrAuthConfig: schema.MapAttribute{
				ElementType: types.StringType,
				Computed:    true,
				MarkdownDescription: "What the provider needs besides the credentials, such as a region; null when " +
					"the secret has none. It is no secret to the server, which returns it to everybody who may " +
					"read the secret.",
			},
			attrSecretValueKeys: schema.SetAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "The keys of the value of the secret, which are names such as `api_key`.",
			},
			attrCreatedAt: schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "When the secret was created, in milliseconds since the Unix epoch.",
			},
		},
	}
}

func (d *gatewaySecretDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot(attrID), path.MatchRoot(attrName)),
	}
}

func (d *gatewaySecretDataSource) Configure(
	_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse,
) {
	d.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *gatewaySecretDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config gatewaySecretDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := d.data.server(ctx, capability.Gateway)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	place, ok := gatewayPlaceOf(mlflow, info, config.Workspace, &resp.Diagnostics)
	if !ok {
		return
	}
	secret, failure := lookUp(ctx, place, gatewaySecretKind, config.ID, config.Name,
		secretNamed(place.scoped, config.Name.ValueString()), place.scoped.GetGatewaySecret)
	if failure != nil {
		resp.Diagnostics.Append(failure)
		return
	}
	// What the resource keeps of a secret, by the same rule: the keys of the
	// value and nothing of the masks the server shows for them.
	held, diags := gatewaySecretState(ctx, secret, workspaceOf(place.scoped, place.info), types.Int64Null())
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, gatewaySecretDataModel{
		ID: held.ID, Name: held.Name, Workspace: held.Workspace, LLMProvider: held.LLMProvider,
		AuthConfig: held.AuthConfig, SecretValueKeys: held.SecretValueKeys, CreatedAt: held.CreatedAt,
	})...)
}
