package provider

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*roleDataSource)(nil)

// attrPermissions is what a role lets, which only its data source lists: to
// the resources each permission is a resource of its own.
const attrPermissions = "permissions"

type roleDataSource struct {
	data *providerData
}

func newRoleDataSource() datasource.DataSource {
	return &roleDataSource{}
}

// roleDataModel is what the data source says of a role: what the resource
// has in its state, and the permissions of the role beside it.
type roleDataModel struct {
	ID          types.Int64         `tfsdk:"id"`
	Name        types.String        `tfsdk:"name"`
	Workspace   types.String        `tfsdk:"workspace"`
	Description types.String        `tfsdk:"description"`
	Permissions []rolePermissionRow `tfsdk:"permissions"`
}

// rolePermissionRow is one permission of a role in the list of its data
// source.
type rolePermissionRow struct {
	ID              types.Int64  `tfsdk:"id"`
	ResourceType    types.String `tfsdk:"resource_type"`
	ResourcePattern types.String `tfsdk:"resource_pattern"`
	Permission      types.String `tfsdk:"permission"`
}

func (d *roleDataSource) Metadata(
	_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_role"
}

func (d *roleDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: fmt.Sprintf("An existing role of MLflow's basic-auth app, looked up by its name in a "+
			"workspace, with what it lets its holders do. It is how a configuration gets the `id` of a role that it "+
			"does not manage, such as the roles `%s` and `%s` that the server makes for every workspace it creates, to "+
			"give the role to a user with an `mlflow_role_assignment`. The server shows the roles of a workspace to an "+
			"administrator and to every user who holds a role there.", client.ManagerRole, client.MemberRole),
		Attributes: map[string]schema.Attribute{
			attrID: schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "Number the server gave the role. It is what `role_id` of an " +
					"`mlflow_role_assignment` and of an `mlflow_role_permission` takes.",
			},
			attrName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("The name to look up, exactly as the role has it: the server compares "+
					"a name exactly, the case of the letters and white space included. A name that starts with `%s` is "+
					"an error: in a role of such a name the server keeps the permissions that one user holds directly, "+
					"which are `mlflow_user_permission` resources.", client.DirectPermissionsPrefix),
				Validators: []validator.String{lookedUpRoleName{}},
			},
			attrWorkspace: dataWorkspaceAttribute(),
			attrDescription: schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Description of the role; null when it has none.",
			},
			attrPermissions: schema.ListNestedAttribute{
				Computed: true,
				MarkdownDescription: "What the role lets its holders do, one entry for each of its permissions, sorted " +
					"by `resource_type` and then by `resource_pattern`: a role has one permission at most for a type " +
					"and a pattern. An empty list for a role without a permission.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						attrID: schema.Int64Attribute{
							Computed:            true,
							MarkdownDescription: "Number the server gave the permission.",
						},
						attrResourceType: schema.StringAttribute{
							Computed: true,
							MarkdownDescription: fmt.Sprintf("Type of the objects the permission is for, such as `%s`. "+
								"`%s` is the workspace of the role itself.", resourceTypeExperiment, resourceTypeWorkspace),
						},
						attrResourcePattern: schema.StringAttribute{
							Computed: true,
							MarkdownDescription: fmt.Sprintf("Which objects of the type the permission is for: `%s` for "+
								"every one in the workspace of the role, or the id or the name of one.", everyObject),
						},
						attrPermission: schema.StringAttribute{
							Computed: true,
							MarkdownDescription: fmt.Sprintf("What the holders of the role may do with those objects, "+
								"such as `%s` or `%s`.", permissionRead, permissionManage),
						},
					},
				},
			},
		},
	}
}

func (d *roleDataSource) Configure(
	_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse,
) {
	d.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// lookedUpRoleName accepts the name of a role that somebody created. What
// such a name may be beyond that is for the server to say, which stored
// names on older releases that the resource refuses today: a name that no
// role has is one that is not found.
type lookedUpRoleName struct{}

func (lookedUpRoleName) Description(context.Context) string {
	return "must not be empty and must not start with " + client.DirectPermissionsPrefix +
		", which the server keeps for roles of its own"
}

func (v lookedUpRoleName) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v lookedUpRoleName) ValidateString(
	_ context.Context, req validator.StringRequest, resp *validator.StringResponse,
) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if summary, detail, refused := notLookedUp(req.ConfigValue.ValueString()); refused {
		resp.Diagnostics.AddAttributeError(req.Path, summary, detail)
	}
}

// notLookedUp says why the data source does not look for a role of a name,
// and reports whether there is a reason. A role of the server's own is not
// read as a role, as the resource does not manage it as one: the list of a
// workspace has it, with what its user holds directly, and nobody is given
// it.
func notLookedUp(name string) (summary, detail string, refused bool) {
	switch {
	case name == "":
		return "Invalid role name", "The name is empty, and every role has a name.", true
	case strings.HasPrefix(name, client.DirectPermissionsPrefix):
		return "The role is one of the server's own", fmt.Sprintf("The name %q starts with %s: that is the name of a "+
			"role in which MLflow keeps the permissions that a single user holds directly. The server makes, finds and "+
			"deletes such a role itself, and nobody is given it, so it is not read as a role. What it holds are "+
			"`mlflow_user_permission` resources, one for each permission of its user.",
			name, client.DirectPermissionsPrefix), true
	}
	return "", "", false
}

func (d *roleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config roleDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := d.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := config.Name.ValueString()
	if summary, detail, refused := notLookedUp(name); refused {
		resp.Diagnostics.AddAttributeError(path.Root(attrName), summary, detail)
		return
	}
	if !info.WorkspacesEnabled {
		if detail, refused := withoutWorkspaces(config.Workspace, mlflow); refused {
			resp.Diagnostics.AddAttributeError(path.Root(attrWorkspace), withoutWorkspacesSummary, detail)
			return
		}
	}
	// The client of the workspace is for the question whether the server
	// has it, and for the sentences about it. The list of the roles carries
	// no header: its workspace is a parameter.
	scoped := inWorkspace(mlflow, info, config.Workspace)
	workspace := workspaceOf(scoped, info)
	origin := namedOrProvider(config.Workspace, workspaceOfDataSource)

	role, found, err := roleNamed(ctx, mlflow, workspace, name)
	switch {
	case client.IsPermissionDenied(err):
		summary, detail := rolesNotShown(ctx, scoped, info, workspace, origin, err)
		resp.Diagnostics.AddError(summary, detail)
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot list the roles of the workspace", roleKind.explain(err, origin))
		return
	case !found:
		// The server answers an administrator with no roles for a workspace
		// it does not have, and before MLflow 3.18.0 it stores a role for
		// such a workspace: only the workspace itself tells.
		detail := fmt.Sprintf("The MLflow server at %s has no role named %q%s. The server compares a name exactly, the "+
			"case of the letters and white space included.", mlflow.TrackingURI(), name, inTheWorkspace(scoped, info))
		if info.WorkspacesEnabled {
			switch err := scoped.PingWorkspace(ctx); {
			case client.IsWorkspaceMissing(err):
				addWorkspaceError(&resp.Diagnostics, origin, noSuchWorkspaceSummary,
					fmt.Sprintf("The MLflow server at %s has no workspace %q, so it has no role named %q there.\n\n%s",
						mlflow.TrackingURI(), workspace, name, lookedUpWorkspace(origin)))
				return
			case err != nil:
				// Whether the server has the workspace is open then, also for
				// a name that it refuses as the name of a workspace. The error
				// says so, and what the server answered.
				detail += fmt.Sprintf("\n\nA workspace that the server does not have has no such role either, so the "+
					"provider asked the server whether it has the workspace %q, and that failed: %s",
					workspace, sentence(err.Error()))
			}
		}
		resp.Diagnostics.AddError("No such role", detail)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, roleDataModel{
		ID:          types.Int64Value(role.ID),
		Name:        types.StringValue(role.Name),
		Workspace:   types.StringValue(role.Workspace),
		Description: textOrNull(role.Description),
		Permissions: permissionRows(role.Permissions),
	})...)
}

// noSuchWorkspaceSummary titles the error of a data source for a workspace
// that the server says it does not have.
const noSuchWorkspaceSummary = "The workspace does not exist"

// addWorkspaceError reports an error about the workspace of a lookup. It is
// an error of the attribute only when the data source names the workspace
// itself: the CLI prints the line of the attribute with it, and a name that
// came from the provider configuration was not given there.
func addWorkspaceError(diags *diag.Diagnostics, origin workspaceOrigin, summary, detail string) {
	if origin == workspaceOfDataSource {
		diags.AddAttributeError(path.Root(attrWorkspace), summary, detail)
		return
	}
	diags.AddError(summary, detail)
}

// lookedUpWorkspace says where the workspace of the lookup came from, and
// for one that the data source names itself what orders the lookup after a
// workspace of the same configuration. Both CLIs read a data source while
// they plan, before anything is created, unless one of its arguments refers
// to a resource that the plan changes: the name of a workspace that is
// written out, or that comes through a local value, is looked for in a
// workspace that is not there yet.
func lookedUpWorkspace(origin workspaceOrigin) string {
	text := roleKind.originText(origin)
	if origin == workspaceOfDataSource {
		text += " A workspace that this configuration creates is there in time when the attribute refers to the " +
			"`mlflow_workspace` resource itself, as in `workspace = mlflow_workspace.<name>.name`: the role is then " +
			"looked up during the apply, after the workspace was created. The page of this data source says what that " +
			"reference costs on later changes of the workspace, and how a `terraform_data` resource in between avoids it."
	}
	return text
}

// rolesNotShown is the error for a list of roles that the basic-auth app
// refuses. The app shows the roles of a workspace to an administrator and
// to every user who holds a role in it, one of the server's own included,
// and refuses everybody else in one sentence, whether the server has the
// workspace or not. The request that every user may send tells the two
// apart on most releases, so it is asked: a workspace that is missing is a
// name to correct, and one that is there needs a role for the provider's
// user.
func rolesNotShown(
	ctx context.Context, scoped *client.Client, info capability.ServerInfo, workspace string, origin workspaceOrigin,
	refusal error,
) (summary, detail string) {
	const shown = "MLflow's basic-auth app shows the roles of a workspace to an administrator and to every user who " +
		"holds a role in that workspace. It refuses everybody else in the same words, whether the server has the " +
		"workspace or not."
	summary = "The roles of the workspace are not shown to the provider's user"
	if !info.WorkspacesEnabled {
		return summary, fmt.Sprintf("%s\n\n%s A server without workspaces keeps its roles in the workspace %q, where "+
			"%s holds none.", sentence(refusal.Error()), shown, client.DefaultWorkspace, theProvidersUser(info))
	}
	switch err := scoped.PingWorkspace(ctx); {
	case client.IsWorkspaceMissing(err):
		return noSuchWorkspaceSummary, fmt.Sprintf("%s\n\n%s The MLflow server at %s has no workspace %q.\n\n%s",
			sentence(refusal.Error()), shown, scoped.TrackingURI(), workspace, lookedUpWorkspace(origin))
	case err != nil:
		return summary, fmt.Sprintf("%s\n\n%s So the server has no workspace %q, or %s holds no role in it. The "+
			"provider asked the server which of the two it is, and that failed: %s",
			sentence(refusal.Error()), shown, workspace, theProvidersUser(info), sentence(err.Error()))
	}
	return summary, fmt.Sprintf("%s\n\n%s The server has the workspace %q, so %s holds no role in it.",
		sentence(refusal.Error()), shown, workspace, theProvidersUser(info))
}

// theProvidersUser names the user the provider is to the server, in a sentence
// about what the server shows that user. A server that does not say who the
// user is leaves the name out.
func theProvidersUser(info capability.ServerInfo) string {
	if info.CurrentUser == "" {
		return "the provider's user"
	}
	return fmt.Sprintf("the provider's user %q", info.CurrentUser)
}

// permissionRows is the list of the permissions of a role, in an order that
// no database decides. The server returns them as its database does, and
// PostgreSQL returns a row that was updated in another place than before.
// A role has one permission at most for a type and a pattern, so the two
// are the key a reader looks an entry up by, and the order follows them. The
// id of a permission would do as well for the order and says nothing to a
// reader: it changes when somebody removes a permission and adds it again.
//
// The list is never null: a role without a permission has an empty one.
func permissionRows(permissions []client.RolePermission) []rolePermissionRow {
	sorted := slices.Clone(permissions)
	slices.SortFunc(sorted, func(a, b client.RolePermission) int {
		return cmp.Or(
			strings.Compare(a.ResourceType, b.ResourceType),
			strings.Compare(a.ResourcePattern, b.ResourcePattern),
			cmp.Compare(a.ID, b.ID),
		)
	})
	rows := make([]rolePermissionRow, 0, len(sorted))
	for _, permission := range sorted {
		rows = append(rows, rolePermissionRow{
			ID:              types.Int64Value(int64(permission.ID)),
			ResourceType:    types.StringValue(permission.ResourceType),
			ResourcePattern: types.StringValue(permission.ResourcePattern),
			Permission:      types.StringValue(permission.Permission),
		})
	}
	return rows
}
