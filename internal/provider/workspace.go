package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// workspaceAttribute is the workspace of a resource whose object lives in
// one. It is computed, so that the state keeps where the object is, and a
// change of it is a replacement: nothing moves between workspaces.
func workspaceAttribute(description string) schema.StringAttribute {
	return schema.StringAttribute{
		Optional:            true,
		Computed:            true,
		MarkdownDescription: description,
		Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.UseStateForUnknown(),
			stringplanmodifier.RequiresReplace(),
		},
	}
}

// inWorkspace returns the client for the workspace an object lives in. On a
// server without workspaces there is nothing to select, and the header
// that selects one would fail every request. A workspace that is not known
// leaves the choice to the provider's configuration.
func inWorkspace(mlflow *client.Client, info capability.ServerInfo, workspace types.String) *client.Client {
	if !info.WorkspacesEnabled || workspace.IsNull() || workspace.IsUnknown() {
		return mlflow
	}
	return mlflow.InWorkspace(workspace.ValueString())
}

// effectiveWorkspace is the workspace the provider's own configuration
// selects on a server with workspaces.
func effectiveWorkspace(mlflow *client.Client) string {
	if workspace := mlflow.Workspace(); workspace != "" {
		return workspace
	}
	return client.DefaultWorkspace
}

// workspaceOf is the workspace the calls of a client go to, for an object
// whose answers do not name it: a registered model, unlike an experiment,
// is returned without its workspace. A server without workspaces reports
// the default one for everything it holds, and so does this.
func workspaceOf(scoped *client.Client, info capability.ServerInfo) string {
	if !info.WorkspacesEnabled {
		return client.DefaultWorkspace
	}
	return effectiveWorkspace(scoped)
}

// importIDIn is the id `terraform import` takes for an object that is id in
// its workspace: with the workspace in front on a server that has
// workspaces, so that the command works whatever workspace the provider is
// configured for.
func importIDIn(info capability.ServerInfo, workspace, id string) string {
	if info.WorkspacesEnabled {
		return workspace + "/" + id
	}
	return id
}

// workspaceOrigin is where the workspace of a request came from. An error
// about a workspace the server does not have says it after the error
// itself, and with it what there is to correct.
type workspaceOrigin int

const (
	// workspaceOfState is for a resource that is in the state: it is read,
	// changed and destroyed in the workspace the state keeps for it.
	workspaceOfState workspaceOrigin = iota
	workspaceOfResource
	workspaceOfDataSource
	workspaceOfImportID
	workspaceOfProvider
)

// originText is the sentence of an origin.
func (k kind) originText(origin workspaceOrigin) string {
	switch origin {
	case workspaceOfState:
		// A workspace that is deleted takes what it holds with it, or
		// leaves it to the default workspace: the delete said which. So
		// there may be nothing left to import, and the configuration that
		// has the workspace creates both again.
		return fmt.Sprintf("The %s is kept in the Terraform state. If the workspace was renamed or deleted, or "+
			"%s was moved to another one, remove the resource from the state with `terraform state rm`. Then "+
			"import it from where it is now, or, if it was deleted with its workspace, let the next apply create "+
			"it again.", k.noun, k.moved)
	case workspaceOfResource:
		return "The workspace is the one the workspace attribute of this resource names. Correct the name, or " +
			"create the workspace first."
	case workspaceOfDataSource:
		return "The workspace is the one the workspace attribute of this data source names. Correct the name."
	case workspaceOfImportID:
		return "The workspace is the one the import ID names, in front of the slash. Correct the name."
	default:
		return "The workspace is the one of the provider configuration: its workspace attribute, or the " +
			"MLFLOW_WORKSPACE environment variable. Correct the name, or create the workspace first."
	}
}

// namedOrProvider is the origin of the workspace of a request that is not
// about a resource in the state: the object's own setting when it has one,
// the provider's otherwise.
func namedOrProvider(own types.String, named workspaceOrigin) workspaceOrigin {
	if isSet(own) {
		return named
	}
	return workspaceOfProvider
}

// planWorkspace settles, in the plan of a resource whose object lives in a
// workspace, what only the server can tell: whether there are workspaces
// at all, and with them which workspace an object without one in its
// configuration belongs to. configured is the workspace attribute of the
// configuration. known, when there is one, is called once the server has
// said what it is, for what else a resource has to settle with that.
func planWorkspace(
	ctx context.Context, data *providerData, what kind, feature capability.Feature,
	req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse, configured types.String,
	known func(mlflow *client.Client, info capability.ServerInfo),
) {
	if req.Plan.Raw.IsNull() || !data.configured() {
		// A destroy plans nothing. Without a client the provider block
		// waits for values of this apply, and the workspace stays open.
		return
	}
	if req.State.Raw.IsNull() {
		// An object that is yet to be created may belong to a server that
		// the same apply starts. Terraform plans it once more during the
		// apply, right before the create, and everything below is settled
		// then.
		if err := data.unanswered(ctx); err != nil {
			resp.Diagnostics.AddWarning("The MLflow server does not answer yet",
				fmt.Sprintf("%s.\n\nThe plan goes on without the server, which may be one that this apply starts: "+
					"the workspace of the %s is known after the apply, and what the server refuses of "+
					"this configuration is reported when the %s is created.", err, what.noun, what.noun))
			return
		}
	}
	mlflow, info, diags := data.server(ctx, feature)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known != nil {
		known(mlflow, info)
	}
	if !info.WorkspacesEnabled {
		if detail, refused := withoutWorkspaces(configured, mlflow); refused {
			resp.Diagnostics.AddAttributeError(path.Root(attrWorkspace), withoutWorkspacesSummary, detail)
		}
		return
	}
	if !configured.IsNull() {
		return
	}
	// Nothing in the configuration: the object belongs where the provider
	// works. When the state says otherwise, the provider was pointed at
	// another workspace since the object was created. The object is still
	// where it was, so that is a replacement, shown in the plan, and never
	// a reason to look for it in the new workspace, find nothing and call
	// it gone.
	effective := types.StringValue(effectiveWorkspace(mlflow))
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(attrWorkspace), effective)...)
	if req.State.Raw.IsNull() {
		return
	}
	var kept types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(attrWorkspace), &kept)...)
	if kept.IsNull() || kept.Equal(effective) {
		return
	}
	resp.RequiresReplace = append(resp.RequiresReplace, path.Root(attrWorkspace))
	// A replacement destroys the object where it is and creates one where
	// the provider works now. Nobody wrote this one into the resource: it
	// follows from the provider's workspace alone, for every object that
	// names none. A workspace the server does not have is then a misspelt
	// one, and the apply would destroy them all and create nothing. A
	// workspace that the resource names itself is not asked for: it may be
	// one that the same apply creates.
	if client.IsWorkspaceMissing(mlflow.PingWorkspace(ctx)) {
		resp.Diagnostics.AddError("The workspace of the provider does not exist",
			fmt.Sprintf("The provider is configured for the workspace %q, which the MLflow server at %s does not "+
				"have. This %s lives in the workspace %q and names none in its configuration, so the "+
				"plan would replace it: destroy it where it is, and fail to create it in a workspace that does "+
				"not exist.\n\nCorrect the workspace of the provider, which is its workspace attribute or the "+
				"MLFLOW_WORKSPACE environment variable. To keep the %s where it is whatever the "+
				"provider works in, set workspace = %q on the resource.",
				effective.ValueString(), mlflow.TrackingURI(), what.noun, kept.ValueString(), what.noun,
				kept.ValueString()))
	}
}

// withoutWorkspacesSummary titles the error for a workspace that a server
// without workspaces cannot have.
const withoutWorkspacesSummary = "The server runs without workspaces"

// withoutWorkspaces returns the detail of the error for the workspace a
// configuration names for a server without workspaces, and whether there is
// one. Such a server reports the default workspace for everything it holds.
// That name is what the state shows, so it is what a configuration says
// that Terraform generated from an import, and what an attribute evaluates
// to that follows the workspace of another resource: it is accepted, and
// selects nothing. Any other name is a mistake.
func withoutWorkspaces(configured types.String, mlflow *client.Client) (detail string, refused bool) {
	if !isSet(configured) || configured.ValueString() == client.DefaultWorkspace {
		return "", false
	}
	return fmt.Sprintf("workspace is set to %q, and the MLflow server at %s runs without workspaces. Remove the "+
		"attribute, or start the server with --enable-workspaces. The one name such a server takes is %q, "+
		"which is what it reports for everything it holds.",
		configured.ValueString(), mlflow.TrackingURI(), client.DefaultWorkspace), true
}

// importWorkspace takes the workspace an import ID names in front of its
// first slash and writes it to the state the import makes. It reports
// whether the import can go on.
//
// A server without workspaces reports the default one for everything it
// holds. That name in front is taken there, as the workspace attribute
// takes it (see withoutWorkspaces), and selects nothing: the state is the
// one of an import without it, whose read writes the name. Any other name
// is a mistake; rest is the import ID that works there.
func importWorkspace(
	ctx context.Context, data *providerData, what kind, feature capability.Feature,
	req resource.ImportStateRequest, resp *resource.ImportStateResponse, workspace, rest string,
) bool {
	mlflow, info, diags := data.server(ctx, feature)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return false
	}
	if !info.WorkspacesEnabled {
		if workspace == client.DefaultWorkspace {
			return true
		}
		resp.Diagnostics.AddError(withoutWorkspacesSummary,
			fmt.Sprintf("The import ID %q names the workspace %q, and the MLflow server at %s runs without "+
				"workspaces. Import the %s by %s alone: %s. The one name such a server takes in front is %q, which is "+
				"what it reports for everything it holds.",
				req.ID, workspace, mlflow.TrackingURI(), what.noun, importedBy(what), rest, client.DefaultWorkspace))
		return false
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrWorkspace), workspace)...)
	return !resp.Diagnostics.HasError()
}

// importedBy names what the import ID of a kind is without a workspace.
func importedBy(what kind) string {
	switch what {
	case experimentKind, webhookKind, gatewaySecretKind, gatewayModelDefinitionKind, gatewayEndpointKind, budgetPolicyKind,
		roleKind:
		return "its id"
	case aliasKind:
		return "the name of its model and its own"
	default:
		return "its name"
	}
}
