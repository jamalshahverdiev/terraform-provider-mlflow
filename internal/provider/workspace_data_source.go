package provider

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*workspaceDataSource)(nil)

type workspaceDataSource struct {
	data *providerData
}

func newWorkspaceDataSource() datasource.DataSource {
	return &workspaceDataSource{}
}

// workspaceDataModel is what a data source says of a workspace: what the
// resource has in its state, without the delete mode, which is a setting of
// the destroy of the resource and nothing the server knows. It is also one
// entry of the list of mlflow_workspaces.
type workspaceDataModel struct {
	Name                types.String `tfsdk:"name"`
	Description         types.String `tfsdk:"description"`
	DefaultArtifactRoot types.String `tfsdk:"default_artifact_root"`
}

// shownWorkspaces says, in the descriptions of the two data sources, which
// workspaces a server shows to whom.
const shownWorkspaces = "Under MLflow's basic-auth app those are all of them for an administrator, and for every " +
	"other user the workspaces in which the user was given a role."

// The descriptions of what the two data sources say of a workspace.
const (
	workspaceDescriptionText = "Description of the workspace; null when it has none."
	workspaceRootText        = "Where the experiments of the workspace keep their artifacts; null when the workspace " +
		"uses the artifact root of the server."
)

func (d *workspaceDataSource) Metadata(
	_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_workspace"
}

func (d *workspaceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An existing workspace of an MLflow server that runs with workspaces, looked up by its " +
			"name among the workspaces the server shows the provider's user. " + shownWorkspaces,
		Attributes: map[string]schema.Attribute{
			attrName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The name to look up. The workspace that every server with workspaces has is " +
					"`" + client.DefaultWorkspace + "`.",
				Validators: []validator.String{workspaceName{}},
			},
			attrDescription: schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: workspaceDescriptionText,
			},
			attrDefaultArtifactRoot: schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: workspaceRootText,
			},
		},
	}
}

func (d *workspaceDataSource) Configure(
	_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse,
) {
	d.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// Read looks the workspace up in the list of the workspaces, and does not
// read it by its name. The list has everything the data source returns, and
// it is the one way that works for a user who is not an administrator on
// every release: the read of a single workspace is refused to the holders of
// its roles on some releases (capability.WorkspaceReadWithARole), and given
// to users without any role on older ones (capability.WorkspaceAccessChecked).
// The list is the same on all of them: the workspaces the server means the
// user to see.
func (d *workspaceDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config workspaceDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := d.data.server(ctx, capability.Workspaces)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := config.Name.ValueString()
	workspaces, err := mlflow.ListWorkspaces(ctx)
	if err != nil {
		resp.Diagnostics.AddError(cannotListWorkspacesSummary, err.Error())
		return
	}
	index := slices.IndexFunc(workspaces, func(workspace client.Workspace) bool { return workspace.Name == name })
	if index < 0 {
		summary, detail := workspaceNotListed(ctx, mlflow, info, name)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, workspaceDataState(workspaces[index]))...)
}

const cannotListWorkspacesSummary = "Cannot list the workspaces"

// workspaceDataState is what a data source says of a workspace as the
// server returned it. An empty description is none, as for the resource.
func workspaceDataState(workspace client.Workspace) workspaceDataModel {
	return workspaceDataModel{
		Name:                types.StringValue(workspace.Name),
		Description:         textOrNull(workspace.Description),
		DefaultArtifactRoot: textOrNull(workspace.DefaultArtifactRoot),
	}
}

// workspaceNotListed is the error for a workspace that the list of the
// server does not have. To an administrator, and on a server without the
// basic-auth app, the list has every workspace, so the workspace does not
// exist. Every other user is shown the workspaces in which it was given a
// role: one that is not among them may exist all the same. The request that
// every user may send tells on most releases, so it is asked, and where it
// does not tell the error says both readings.
func workspaceNotListed(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, name string,
) (summary, detail string) {
	const noSuch = "No such workspace"
	missing := fmt.Sprintf("The MLflow server at %s has no workspace named %q.", mlflow.TrackingURI(), name)
	if !info.AuthEnabled || info.IsAdmin {
		return noSuch, missing
	}
	const shown = "MLflow's basic-auth app lists every workspace for an administrator, and for every other user the " +
		"workspaces in which the user was given a role."
	summary = "The workspace is not shown to the provider's user"
	switch err := mlflow.InWorkspace(name).PingWorkspace(ctx); {
	case client.IsWorkspaceMissing(err):
		return noSuch, missing
	case err != nil:
		return summary, fmt.Sprintf("The MLflow server at %s lists no workspace named %q for %s. %s So the workspace "+
			"does not exist, or the user has no role in it. The provider asked the server which of the two it is, and "+
			"that failed: %s", mlflow.TrackingURI(), name, theProvidersUser(info), shown, sentence(err.Error()))
	}
	return summary, fmt.Sprintf("The MLflow server at %s has a workspace named %q and does not list it for %s. %s "+
		"The user has no role in this one: an `mlflow_role_assignment` gives one.",
		mlflow.TrackingURI(), name, theProvidersUser(info), shown)
}
