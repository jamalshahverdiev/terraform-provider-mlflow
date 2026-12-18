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
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var (
	_ datasource.DataSourceWithConfigure        = (*gatewayEndpointDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*gatewayEndpointDataSource)(nil)
)

type gatewayEndpointDataSource struct {
	data *providerData
}

func newGatewayEndpointDataSource() datasource.DataSource {
	return &gatewayEndpointDataSource{}
}

func (d *gatewayEndpointDataSource) Metadata(
	_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_gateway_endpoint"
}

func (d *gatewayEndpointDataSource) Schema(
	_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An existing endpoint of MLflow's AI Gateway, looked up by its id or by its name. " +
			"Exactly one of `id` and `name` has to be set.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The id to look up, `e-` and 32 hexadecimal digits. Set by the lookup when the " +
					"endpoint is found by `name`.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrName: schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The name to look up, exactly as the endpoint has it: names are case-sensitive. " +
					"Set by the lookup when the endpoint is found by `id`.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrWorkspace: dataWorkspaceAttribute(),
			attrModels: schema.ListNestedAttribute{
				Computed: true,
				MarkdownDescription: "The model definitions the endpoint routes to, in the order the server returns " +
					"them, which means nothing to it. An endpoint whose last model was detached has none.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						attrModelDefinitionID: schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "Id of the model definition.",
						},
						attrLinkageType: schema.StringAttribute{
							Computed: true,
							MarkdownDescription: "`" + client.GatewayPrimary + "` for a model that takes its share of " +
								"the calls, `" + client.GatewayFallback + "` for one that is tried when a primary model fails.",
						},
						attrWeight: schema.Float32Attribute{
							Computed:            true,
							MarkdownDescription: "Share of the calls among the primary models.",
						},
						attrFallbackOrder: schema.Int64Attribute{
							Computed:            true,
							MarkdownDescription: "Place of a fallback among the fallbacks; null when it has none.",
						},
					},
				},
			},
			attrRoutingStrategy: schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "How the calls are shared among the primary models; null when the endpoint has none.",
			},
			attrFallback: schema.SingleNestedAttribute{
				Computed: true,
				MarkdownDescription: "How the endpoint goes on to its fallback models; null when it has no fallback " +
					"configuration.",
				Attributes: map[string]schema.Attribute{
					attrStrategy: schema.StringAttribute{
						Computed:            true,
						MarkdownDescription: "The strategy, such as `" + client.GatewaySequential + "`.",
					},
					attrMaxAttempts: schema.Int64Attribute{
						Computed:            true,
						MarkdownDescription: "How many fallbacks are tried at most; null for all of them.",
					},
				},
			},
			attrUsageTracking: schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether the server traces the calls of the endpoint to an experiment.",
			},
			attrExperimentID: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Id of the experiment the calls are traced to; null when the endpoint names " +
					"none. The server keeps it while usage tracking is switched off.",
			},
			attrTags: schema.MapAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "Every tag of the endpoint.",
			},
			attrCreatedAt: schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "When the endpoint was created, in milliseconds since the Unix epoch.",
			},
		},
	}
}

func (d *gatewayEndpointDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot(attrID), path.MatchRoot(attrName)),
	}
}

func (d *gatewayEndpointDataSource) Configure(
	_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse,
) {
	d.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *gatewayEndpointDataSource) Read(
	ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse,
) {
	var config gatewayEndpointModel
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
	endpoint, failure := lookUp(ctx, place, gatewayEndpointKind, config.ID, config.Name,
		endpointNamed(place.scoped, config.Name.ValueString()), place.scoped.GetGatewayEndpoint)
	if failure != nil {
		resp.Diagnostics.Append(failure)
		return
	}
	// Without a reference: the models in the order of the server, and every
	// tag, whatever its namespace.
	state, diags := endpointState(ctx, endpoint, workspaceOf(place.scoped, place.info), gatewayEndpointModel{})
	resp.Diagnostics.Append(diags...)
	state.Tags, diags = types.MapValueFrom(ctx, types.StringType, endpoint.Tags)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}
