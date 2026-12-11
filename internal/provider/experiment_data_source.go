package provider

import (
	"context"
	"fmt"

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
	_ datasource.DataSourceWithConfigure        = (*experimentDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*experimentDataSource)(nil)
)

type experimentDataSource struct {
	data *providerData
}

func newExperimentDataSource() datasource.DataSource {
	return &experimentDataSource{}
}

type experimentDataModel struct {
	ID               types.String `tfsdk:"id"`
	Name             types.String `tfsdk:"name"`
	Workspace        types.String `tfsdk:"workspace"`
	ArtifactLocation types.String `tfsdk:"artifact_location"`
	LifecycleStage   types.String `tfsdk:"lifecycle_stage"`
	CreationTime     types.Int64  `tfsdk:"creation_time"`
	LastUpdateTime   types.Int64  `tfsdk:"last_update_time"`
	Tags             types.Map    `tfsdk:"tags"`
}

func (d *experimentDataSource) Metadata(
	_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_experiment"
}

func (d *experimentDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An existing MLflow experiment, looked up by its name or by its id. Exactly one of " +
			"`name` and `id` has to be set. An experiment that was deleted and can still be restored is found " +
			"too: MLflow keeps it, and its name, until it is removed for good. Check `lifecycle_stage`.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The `experiment_id` to look up, a number in a string. Set by the lookup when " +
					"the experiment is found by `name`.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrName: schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The name to look up, exactly as the experiment has it: names are " +
					"case-sensitive. Set by the lookup when the experiment is found by `id`.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrWorkspace: schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Workspace to look in, on a server that runs with workspaces. Unset, it is " +
					"the workspace of the provider configuration, or the server's `default` workspace. Setting " +
					"it for a server without workspaces is an error; there it shows what the server reports, " +
					"`default`.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrArtifactLocation: schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Where the artifacts of the experiment's runs are stored.",
			},
			attrLifecycleStage: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "`active`, or `deleted` for an experiment that was deleted and can still be " +
					"restored.",
			},
			attrCreationTime: schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "When the experiment was created, in milliseconds since the Unix epoch.",
			},
			"last_update_time": schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "When the experiment was last renamed, deleted or restored, in milliseconds " +
					"since the Unix epoch. A change of its tags does not count.",
			},
			attrTags: schema.MapAttribute{
				ElementType: types.StringType,
				Computed:    true,
				MarkdownDescription: "Every tag of the experiment, including the ones MLflow and its UI write " +
					"under `mlflow.`, such as `mlflow.note.content` for the description shown in the UI.",
			},
		},
	}
}

func (d *experimentDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot(attrID), path.MatchRoot(attrName)),
	}
}

func (d *experimentDataSource) Configure(
	_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse,
) {
	d.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *experimentDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config experimentDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := d.data.server(ctx, capability.Tracking)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if isSet(config.Workspace) && !info.WorkspacesEnabled {
		resp.Diagnostics.AddAttributeError(path.Root(attrWorkspace), "The server runs without workspaces",
			fmt.Sprintf("workspace is set to %q, and the MLflow server at %s runs without workspaces. Remove "+
				"the attribute.", config.Workspace.ValueString(), mlflow.TrackingURI()))
		return
	}
	scoped := inWorkspace(mlflow, info, config.Workspace)

	var (
		experiment client.Experiment
		err        error
		sought     string
	)
	if isSet(config.Name) {
		sought = fmt.Sprintf("named %q", config.Name.ValueString())
		experiment, err = scoped.GetExperimentByName(ctx, config.Name.ValueString())
	} else {
		sought = fmt.Sprintf("with the id %q", config.ID.ValueString())
		experiment, err = scoped.GetExperiment(ctx, config.ID.ValueString())
	}
	switch {
	case client.IsNotFound(err):
		where := ""
		if info.WorkspacesEnabled {
			where = fmt.Sprintf(" in the workspace %q", effectiveWorkspace(scoped))
		}
		resp.Diagnostics.AddError("No such experiment",
			fmt.Sprintf("The MLflow server at %s has no experiment %s%s.", mlflow.TrackingURI(), sought, where))
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the experiment",
			explain(err, namedOrProvider(config.Workspace, workspaceOfDataSource)))
		return
	}
	tags, diags := types.MapValueFrom(ctx, types.StringType, experiment.Tags)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, experimentDataModel{
		ID:               types.StringValue(experiment.ID),
		Name:             types.StringValue(experiment.Name),
		Workspace:        types.StringValue(experiment.Workspace),
		ArtifactLocation: types.StringValue(experiment.ArtifactLocation),
		LifecycleStage:   types.StringValue(experiment.LifecycleStage),
		CreationTime:     types.Int64Value(experiment.CreationTime),
		LastUpdateTime:   types.Int64Value(experiment.LastUpdateTime),
		Tags:             tags,
	})...)
}
