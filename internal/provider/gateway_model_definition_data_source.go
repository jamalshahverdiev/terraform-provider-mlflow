package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

var (
	_ datasource.DataSourceWithConfigure        = (*gatewayModelDefinitionDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*gatewayModelDefinitionDataSource)(nil)
)

type gatewayModelDefinitionDataSource struct {
	data *providerData
}

func newGatewayModelDefinitionDataSource() datasource.DataSource {
	return &gatewayModelDefinitionDataSource{}
}

func (d *gatewayModelDefinitionDataSource) Metadata(
	_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_gateway_model_definition"
}

func (d *gatewayModelDefinitionDataSource) Schema(
	_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An existing model definition of MLflow's AI Gateway, looked up by its id or by its " +
			"name. Exactly one of `id` and `name` has to be set. Its `id` is what an endpoint of another " +
			"configuration names.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The id to look up, `d-` and 32 hexadecimal digits. Set by the lookup when the " +
					"model definition is found by `name`.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrName: schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The name to look up, exactly as the model definition has it: names are " +
					"case-sensitive. Set by the lookup when the model definition is found by `id`.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrWorkspace: dataWorkspaceAttribute(),
			attrSecretID: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Id of the gateway secret the model is called with; null when that secret was " +
					"deleted.",
			},
			attrLLMProvider: schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Provider of the model, such as `openai`. It is the `provider` of MLflow's API.",
			},
			attrModelName: schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Name of the model as its provider knows it.",
			},
			attrCreatedAt: schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "When the model definition was created, in milliseconds since the Unix epoch.",
			},
		},
	}
}

func (d *gatewayModelDefinitionDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot(attrID), path.MatchRoot(attrName)),
	}
}

func (d *gatewayModelDefinitionDataSource) Configure(
	_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse,
) {
	d.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *gatewayModelDefinitionDataSource) Read(
	ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse,
) {
	var config gatewayModelDefinitionModel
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
	definition, failure := lookUp(ctx, place, gatewayModelDefinitionKind, config.ID, config.Name,
		modelDefinitionNamed(place.scoped, config.Name.ValueString()), place.scoped.GetGatewayModelDefinition)
	if failure != nil {
		resp.Diagnostics.Append(failure)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx,
		modelDefinitionState(definition, workspaceOf(place.scoped, place.info)))...)
}
