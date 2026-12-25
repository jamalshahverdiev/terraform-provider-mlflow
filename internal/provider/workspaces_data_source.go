package provider

import (
	"context"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*workspacesDataSource)(nil)

// attrWorkspaces is the list of the data source of the workspaces.
const attrWorkspaces = "workspaces"

type workspacesDataSource struct {
	data *providerData
}

func newWorkspacesDataSource() datasource.DataSource {
	return &workspacesDataSource{}
}

// workspacesDataModel is the list of the workspaces. The names alone are no
// attribute of their own: they are in the list.
type workspacesDataModel struct {
	Workspaces []workspaceDataModel `tfsdk:"workspaces"`
}

func (d *workspacesDataSource) Metadata(
	_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_workspaces"
}

func (d *workspacesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The workspaces of an MLflow server that runs with workspaces, as the server shows them " +
			"to the provider's user. " + shownWorkspaces + " So the list is every workspace of the server only to an " +
			"administrator, and on a server without the app.",
		Attributes: map[string]schema.Attribute{
			attrWorkspaces: schema.ListNestedAttribute{
				Computed: true,
				MarkdownDescription: "The workspaces, sorted by `name`. An empty list for a user who was given no " +
					"role in any workspace.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						attrName: schema.StringAttribute{
							Computed: true,
							MarkdownDescription: "Name of the workspace: what identifies it, and what the `workspace` " +
								"attribute of every other resource and data source takes.",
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
				},
			},
		},
	}
}

func (d *workspacesDataSource) Configure(
	_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse,
) {
	d.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// Read lists what the server shows. On a server without workspaces that is
// the sentence of the capability check, as for everything else about
// workspaces: such a server has none to list. A list with the one workspace
// "default", which is what such a server reports for what it holds, would be
// a workspace that no request can read.
func (d *workspacesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	mlflow, _, diags := d.data.server(ctx, capability.Workspaces)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	workspaces, err := mlflow.ListWorkspaces(ctx)
	if err != nil {
		resp.Diagnostics.AddError(cannotListWorkspacesSummary, err.Error())
		return
	}
	// The tested releases sort the list themselves. The order is a promise
	// of the schema, so it is not left to them.
	slices.SortFunc(workspaces, func(a, b client.Workspace) int { return strings.Compare(a.Name, b.Name) })
	// Never null: a user who is shown no workspace has an empty list.
	listed := make([]workspaceDataModel, 0, len(workspaces))
	for _, workspace := range workspaces {
		listed = append(listed, workspaceDataState(workspace))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, workspacesDataModel{Workspaces: listed})...)
}
