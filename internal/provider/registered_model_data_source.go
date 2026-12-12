package provider

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*registeredModelDataSource)(nil)

type registeredModelDataSource struct {
	data *providerData
}

func newRegisteredModelDataSource() datasource.DataSource {
	return &registeredModelDataSource{}
}

type registeredModelDataModel struct {
	Name                 types.String `tfsdk:"name"`
	Workspace            types.String `tfsdk:"workspace"`
	Description          types.String `tfsdk:"description"`
	Tags                 types.Map    `tfsdk:"tags"`
	Aliases              types.Map    `tfsdk:"aliases"`
	LatestVersion        types.Int64  `tfsdk:"latest_version"`
	CreationTimestamp    types.Int64  `tfsdk:"creation_timestamp"`
	LastUpdatedTimestamp types.Int64  `tfsdk:"last_updated_timestamp"`
}

func (d *registeredModelDataSource) Metadata(
	_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_registered_model"
}

func (d *registeredModelDataSource) Schema(
	_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An existing registered model of the MLflow model registry, looked up by its name, " +
			"with its aliases and its newest version. A prompt, which MLflow keeps in the model registry too, is " +
			"found as what it is: look for the tag `" + client.PromptTag + "` in `tags`.",
		Attributes: map[string]schema.Attribute{
			attrName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The name to look up, exactly as the registered model has it: names are " +
					"case-sensitive.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrWorkspace: schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Workspace to look in, on a server that runs with workspaces. Unset, it is " +
					"the workspace of the provider configuration, or the server's `default` workspace. Setting " +
					"a name other than `default` for a server without workspaces is an error; there it shows `default`.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attrDescription: schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Description of the registered model; null when it has none.",
			},
			attrTags: schema.MapAttribute{
				ElementType: types.StringType,
				Computed:    true,
				MarkdownDescription: "Every tag of the registered model, including the ones MLflow writes under " +
					"`mlflow.`.",
			},
			"aliases": schema.MapAttribute{
				ElementType: types.Int64Type,
				Computed:    true,
				MarkdownDescription: "The aliases of the registered model, each with the version it points to, " +
					"such as `{ champion = 3 }`. An alias whose version was deleted is left out: the older " +
					"supported MLflow releases keep listing such an alias, and the newest removes it.",
			},
			"latest_version": schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "The highest version number the registered model has; null for a model " +
					"without versions. A version that was deleted does not count. It is the highest of what " +
					"MLflow's API calls `latest_versions`, which is not one version but the newest version of " +
					"each stage of the old stage workflow (`None`, `Staging`, `Production`, `Archived`).",
			},
			attrCreationTimestamp: schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "When the registered model was created, in milliseconds since the Unix epoch.",
			},
			"last_updated_timestamp": schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "When the registered model was last renamed, its description written or a " +
					"version added, changed or removed, in milliseconds since the Unix epoch. A change of its " +
					"tags or aliases does not count.",
			},
		},
	}
}

func (d *registeredModelDataSource) Configure(
	_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse,
) {
	d.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *registeredModelDataSource) Read(
	ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse,
) {
	var config registeredModelDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := d.data.server(ctx, capability.Registry)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !info.WorkspacesEnabled {
		if detail, refused := withoutWorkspaces(config.Workspace, mlflow); refused {
			resp.Diagnostics.AddAttributeError(path.Root(attrWorkspace), withoutWorkspacesSummary, detail)
			return
		}
	}
	scoped := inWorkspace(mlflow, info, config.Workspace)
	origin := namedOrProvider(config.Workspace, workspaceOfDataSource)
	name := config.Name.ValueString()

	model, err := scoped.GetRegisteredModel(ctx, name)
	switch {
	case client.IsNotFound(err):
		resp.Diagnostics.AddError("No such registered model",
			fmt.Sprintf("The MLflow server at %s has no registered model named %q%s.",
				mlflow.TrackingURI(), name, inTheWorkspace(scoped, info)))
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the registered model", registeredModelKind.explain(err, origin))
		return
	}
	aliases, err := liveAliases(ctx, scoped, model)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the versions the aliases point to", registeredModelKind.explain(err, origin))
		return
	}
	state := registeredModelDataModel{
		Name:                 types.StringValue(model.Name),
		Workspace:            types.StringValue(workspaceOf(scoped, info)),
		Description:          types.StringNull(),
		LatestVersion:        types.Int64Null(),
		CreationTimestamp:    types.Int64Value(model.CreationTimestamp),
		LastUpdatedTimestamp: types.Int64Value(model.LastUpdatedTimestamp),
	}
	if model.Description != "" {
		state.Description = types.StringValue(model.Description)
	}
	if model.LatestVersion > 0 {
		state.LatestVersion = types.Int64Value(model.LatestVersion)
	}
	state.Tags, diags = types.MapValueFrom(ctx, types.StringType, model.Tags)
	resp.Diagnostics.Append(diags...)
	state.Aliases, diags = types.MapValueFrom(ctx, types.Int64Type, aliases)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// liveAliases returns the aliases of a model that point to a version that
// exists. The two older tested releases keep an alias whose version was
// deleted; asked for each alias, the server says whether its version is
// there, and the data source answers the same on every release.
func liveAliases(ctx context.Context, scoped *client.Client, model client.RegisteredModel) (map[string]int64, error) {
	live := make(map[string]int64, len(model.Aliases))
	// In the order of the aliases, so that two reads send the same requests.
	for _, alias := range slices.Sorted(maps.Keys(model.Aliases)) {
		version := model.Aliases[alias]
		_, err := scoped.GetModelVersion(ctx, model.Name, version)
		switch {
		case client.IsNotFound(err):
			continue
		case err != nil:
			return nil, err
		}
		live[alias] = version
	}
	return live, nil
}
