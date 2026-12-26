package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*workspaceResource)(nil)
	_ resource.ResourceWithImportState = (*workspaceResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*workspaceResource)(nil)
)

// The attributes of a workspace that no other object has.
const (
	attrDefaultArtifactRoot = "default_artifact_root"
	attrDeleteMode          = "delete_mode"
)

// The delete modes, as the configuration spells them: the words of the
// server.
const (
	deleteModeRestrict   = string(client.WorkspaceRestrict)
	deleteModeCascade    = string(client.WorkspaceCascade)
	deleteModeSetDefault = string(client.WorkspaceSetDefault)
)

type workspaceResource struct {
	data *providerData
}

func newWorkspaceResource() resource.Resource {
	return &workspaceResource{}
}

// workspaceModel is the state of a workspace. It has no id: a workspace is
// known by its name, which nothing changes.
type workspaceModel struct {
	Name                types.String `tfsdk:"name"`
	Description         types.String `tfsdk:"description"`
	DefaultArtifactRoot types.String `tfsdk:"default_artifact_root"`
	DeleteMode          types.String `tfsdk:"delete_mode"`
}

func (r *workspaceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_workspace"
}

func (r *workspaceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	hyphens, _ := capability.Lookup(capability.WorkspaceDoubleHyphen)
	resp.Schema = schema.Schema{
		MarkdownDescription: "A workspace of an MLflow server that was started with `--enable-workspaces`: a space of " +
			"its own for experiments, registered models, webhooks and the objects of the AI Gateway, with roles of its " +
			"own. Where the server runs MLflow's basic-auth app, only an administrator can create, change or delete a " +
			"workspace.",
		Attributes: map[string]schema.Attribute{
			attrName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Name of the workspace. It is what identifies the workspace and what "+
					"`terraform import` takes: %d to %d characters, of the letters `a` to `z` in lower case, digits "+
					"and `-`, starting and ending with a letter or a digit, and none of %s, which the server keeps "+
					"for itself. Two `-` in a row need MLflow %s or newer. The server has no way to rename a "+
					"workspace: **a change of this attribute replaces the workspace**, and with it, one after the "+
					"other, every resource that takes its `workspace` from this attribute.",
					minWorkspaceNameLength, maxWorkspaceNameLength, codeList(reservedWorkspaceNames), hyphens.Since),
				Validators:    []validator.String{workspaceName{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrDescription: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Description of the workspace, at least one character. Leave the attribute out " +
					"for a workspace without one: an empty string is an error. Removing it from the configuration " +
					"empties the description on the server.",
				Validators: []validator.String{stringvalidator.UTF8LengthAtLeast(1)},
			},
			attrDefaultArtifactRoot: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Where the experiments of the workspace keep their artifacts: a URI with a " +
					"scheme, such as `s3://bucket/prefix`, or an absolute path, without white space around it and " +
					"without a fragment (a `#` with something after it). Unset, " +
					"the workspace uses the artifact root of the server. A change is for the experiments that are " +
					"created after it: an experiment keeps the location it was created with.",
				Validators: []validator.String{artifactRoot{}},
			},
			attrDeleteMode: schema.StringAttribute{
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString(deleteModeRestrict),
				MarkdownDescription: "What a destroy of this resource does with what the workspace holds, which a " +
					"replacement is too. `RESTRICT`, the default, refuses to destroy a workspace that holds " +
					"something. `SET_DEFAULT` moves everything to the workspace `default`. `CASCADE` deletes " +
					"everything, for good. The roles of the workspace are deleted in each case. The setting exists " +
					"only in Terraform: a change of it changes nothing on the server, and it has to be applied " +
					"before the destroy it is for.",
				Validators: []validator.String{
					stringvalidator.OneOf(deleteModeRestrict, deleteModeSetDefault, deleteModeCascade),
				},
			},
		},
	}
}

func (r *workspaceResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan says in the plan what an apply would be refused: a write by a
// user who is not an administrator, a server without workspaces, a name
// that the release of the server does not take, and the two things that
// nobody can do to the default workspace.
func (r *workspaceResource) ModifyPlan(
	ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse,
) {
	if req.Plan.Raw.Equal(req.State.Raw) {
		// A plan that changes nothing needs nobody's permission.
		return
	}
	var state, planned workspaceModel
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if !req.Plan.Raw.IsNull() {
		resp.Diagnostics.Append(req.Plan.Get(ctx, &planned)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if req.Plan.Raw.IsNull() {
		if state.Name.ValueString() == client.DefaultWorkspace {
			resp.Diagnostics.AddError(defaultStaysSummary, defaultStays)
		}
		// Whether the server lets the provider's user delete a workspace is
		// said by the destroy: its plan is also made for a resource whose
		// server is gone.
		return
	}
	created := req.State.Raw.IsNull() || !planned.Name.Equal(state.Name)
	if created && planned.Name.ValueString() == client.DefaultWorkspace {
		resp.Diagnostics.AddAttributeError(path.Root(attrName), defaultExistsSummary, defaultExists)
		return
	}
	if created && state.Name.ValueString() == client.DefaultWorkspace {
		// Another name is a replacement, which destroys the workspace of
		// the state first.
		resp.Diagnostics.AddAttributeError(path.Root(attrName), defaultStaysSummary, defaultStays)
		return
	}
	if replaced := !req.State.Raw.IsNull() && created; replaced && !planned.DeleteMode.IsUnknown() &&
		modeOf(planned.DeleteMode) != modeOf(state.DeleteMode) {
		// The way out that a refused destroy names does not work in one
		// step with the change of the name, and the plan is where that can
		// still be said in time.
		resp.Diagnostics.AddAttributeWarning(path.Root(attrDeleteMode), modeOfAReplacementSummary,
			fmt.Sprintf("Another name replaces the workspace %q, and the destroy of that replacement reads delete_mode "+
				"from the Terraform state, where it is %s. The mode of the configuration, %s, is for the workspace %q "+
				"that is created. To have the workspace of the state destroyed with it, apply the new mode first, with "+
				"the name unchanged, and change the name after that.",
				state.Name.ValueString(), modeOf(state.DeleteMode), modeOf(planned.DeleteMode), planned.Name.ValueString()))
	}
	if !r.data.configured() {
		// Without a client the provider block waits for values of this
		// apply, and what only the server can tell stays open.
		return
	}
	if req.State.Raw.IsNull() {
		// A workspace that is yet to be created may belong to a server that
		// the same apply starts. Terraform plans it once more during the
		// apply, right before the create.
		if err := r.data.unanswered(ctx); err != nil {
			resp.Diagnostics.AddWarning("The MLflow server does not answer yet",
				fmt.Sprintf("%s.\n\nThe plan goes on without the server, which may be one that this apply starts: "+
					"what the server refuses of this configuration is reported when the workspace is created.", err))
			return
		}
	}
	_, info, diags := r.data.server(ctx, capability.WorkspaceWrites)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() || !created {
		return
	}
	if detail, refused := refusedWorkspaceName(info, planned.Name); refused {
		resp.Diagnostics.AddAttributeError(path.Root(attrName), refusedNameSummary, detail)
	}
}

// What nobody can do to the default workspace, which every server with
// workspaces has from its first start.
const (
	defaultExistsSummary = "The default workspace exists already"
	defaultExists        = "Every MLflow server that runs with workspaces has the workspace \"default\", and nothing " +
		"creates it. To manage its description and its artifact root, import it:\n\n" +
		"  terraform import mlflow_workspace.<name> default\n\n" + importCommandNote

	defaultStaysSummary = "The default workspace cannot be deleted"
	defaultStays        = "Every MLflow server that runs with workspaces has the workspace \"default\", and no request " +
		"deletes it. Nothing was sent to the server.\n\nTo stop managing it, take the resource out of the state with " +
		"`terraform state rm <address>`, or with a `removed` block whose lifecycle says `destroy = false`. The " +
		"workspace stays as it is."
)

const refusedNameSummary = "The server does not take this name"

const modeOfAReplacementSummary = "The replacement destroys the workspace with the delete mode of the state"

// modeOf is the delete mode a destroy uses for a value of the state: a
// state without one, which only an import leaves until its first read, is
// destroyed as RESTRICT says.
func modeOf(mode types.String) string {
	if !isSet(mode) {
		return deleteModeRestrict
	}
	return mode.ValueString()
}

// refusedWorkspaceName says why the release of the server does not take a
// name that the newest tested release does: before the release of the row,
// two hyphens in a row are refused, with a sentence that quotes a pattern.
// A server that does not tell its release is left to answer for itself.
func refusedWorkspaceName(info capability.ServerInfo, name types.String) (detail string, refused bool) {
	if !isSet(name) || !strings.Contains(name.ValueString(), "--") {
		return "", false
	}
	if err := capability.Check(info, capability.WorkspaceDoubleHyphen); err != nil {
		return fmt.Sprintf("The name %q has two hyphens in a row. %s.", name.ValueString(), err), true
	}
	return "", false
}

// refusals is what a write must not send although the plan let it through:
// a value that no plan knew and that turned out to be one the validators
// refuse. The server would take it for another one, an empty description
// for none and a root with white space around it for the root without, and
// the state would not be what the plan said.
//
// kept is the state before an update, and has nothing for a create. A root
// that the plan leaves as the state has it is not sent, so it is not looked
// at: a release before capability.WorkspaceRootChecked stored a relative
// path, and a workspace that was imported with such a root keeps it for as
// long as the configuration ignores the attribute, while its description
// changes.
func (m workspaceModel) refusals(ctx context.Context, kept workspaceModel) diag.Diagnostics {
	var diags diag.Diagnostics
	if !m.Description.IsNull() && m.Description.ValueString() == "" {
		diags.AddAttributeError(path.Root(attrDescription), "The description is empty",
			"description turned out to be an empty string. Nothing was sent to the server. Leave the attribute out, "+
				"or make it null, for a workspace without a description.")
	}
	if !m.DefaultArtifactRoot.IsNull() && !m.DefaultArtifactRoot.Equal(kept.DefaultArtifactRoot) &&
		!validArtifactRoot(m.DefaultArtifactRoot.ValueString()) {
		diags.AddAttributeError(path.Root(attrDefaultArtifactRoot), "Invalid artifact root",
			fmt.Sprintf("default_artifact_root turned out to be %q, and it %s. Nothing was sent to the server.",
				m.DefaultArtifactRoot.ValueString(), artifactRoot{}.Description(ctx)))
	}
	return diags
}

// workspaceFailure adds, to an error of the server about a workspace, what
// a user of the provider needs to know to act on it. The basic-auth app
// refuses a user who is not an administrator every write. Whom it lets read
// a workspace has changed twice: every user at first, then nobody but an
// administrator, and from a later release on whoever has a role in the
// workspace. It gives the same refusal for a workspace that does not exist,
// so a resource whose workspace is gone never reads as gone to such a user.
func workspaceFailure(err error) string {
	if !client.IsPermissionDenied(err) {
		return err.Error()
	}
	return sentence(err.Error()) + fmt.Sprintf("\n\nThe server refuses this to the provider's user. MLflow's "+
		"basic-auth app lets only an administrator create, change or delete a workspace. From MLflow %s on it lets "+
		"another user read a workspace that the user has a role in, and from MLflow %s up to that release it refuses "+
		"the read to every other user. It answers in the same words for a workspace that does not exist. If the "+
		"workspace of a resource that is in the state is gone, the plans of that resource keep failing with this "+
		"refusal: take it out of the state with `terraform state rm <address>`, and create or import it again as an "+
		"administrator.", capability.WorkspaceReadWithARole(), capability.WorkspaceAccessChecked())
}

func (m workspaceModel) settings() client.WorkspaceSettings {
	return client.WorkspaceSettings{
		Name: m.Name.ValueString(),
		// A value that is null is left out of the request.
		Description:         m.Description.ValueString(),
		DefaultArtifactRoot: m.DefaultArtifactRoot.ValueString(),
	}
}

// workspaceState is the state for a workspace as the server returned it.
// The server keeps a description that was taken away as an empty text,
// which is none to the configuration. The delete mode is no setting of the
// server: it stays what the plan or the state before had.
func workspaceState(workspace client.Workspace, deleteMode types.String) workspaceModel {
	return workspaceModel{
		Name:                types.StringValue(workspace.Name),
		Description:         textOrNull(workspace.Description),
		DefaultArtifactRoot: textOrNull(workspace.DefaultArtifactRoot),
		DeleteMode:          deleteMode,
	}
}

func (r *workspaceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan workspaceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.WorkspaceWrites)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(plan.refusals(ctx, workspaceModel{})...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := plan.Name.ValueString()
	if name == client.DefaultWorkspace {
		resp.Diagnostics.AddAttributeError(path.Root(attrName), defaultExistsSummary, defaultExists)
		return
	}
	if detail, refused := refusedWorkspaceName(info, plan.Name); refused {
		resp.Diagnostics.AddAttributeError(path.Root(attrName), refusedNameSummary, detail)
		return
	}
	created, err := mlflow.CreateWorkspace(ctx, plan.settings())
	switch {
	case client.IsAlreadyExists(err), client.IsAmbiguousWrite(err):
		resp.Diagnostics.Append(workspaceNameConflict(ctx, mlflow, name, err))
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot create the workspace", workspaceFailure(err))
		return
	}
	workspace, err := mlflow.GetWorkspace(ctx, name)
	if err != nil {
		// The workspace exists. Without it in the state the next apply
		// would be told that the name is taken.
		resp.Diagnostics.Append(resp.State.Set(ctx, workspaceState(created, plan.DeleteMode))...)
		resp.Diagnostics.AddError("The workspace was created and could not be read",
			fmt.Sprintf("The workspace %q was created, and reading it back failed: %s\n\nIt is in the Terraform "+
				"state. %s", name, workspaceFailure(err), taintedNote))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, workspaceState(workspace, plan.DeleteMode))...)
}

// workspaceNameConflict is the diagnostic for a create that leaves open
// what the server holds under the name: the name is taken, or the answer
// was lost. The workspace is read before anything is said, nothing the
// server said about the name is repeated, and nothing is taken over: the
// provider cannot tell a workspace that its own request made from one that
// was there before.
func workspaceNameConflict(ctx context.Context, mlflow *client.Client, name string, cause error) diag.Diagnostic {
	const summary = "Cannot create the workspace"
	taken := client.IsAlreadyExists(cause)
	_, err := mlflow.GetWorkspace(ctx, name)
	command := workspaceKind.importCommand(name)
	switch {
	case client.IsNotFound(err) && taken:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that a workspace named %q already "+
			"exists, and has none of that name when it is asked for it: it may have been deleted in between. Apply "+
			"again.", name))
	case client.IsNotFound(err):
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe server has no workspace named %q, so the "+
			"request was not applied. Apply again.", sentence(workspaceFailure(cause)), name))
	case err != nil && taken:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that a workspace named %q already "+
			"exists. The provider then read it, to say how to import it, and that failed: %s", name, workspaceFailure(err)))
	case err != nil:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe provider then read the workspace %q, to see "+
			"whether the request was applied, and that failed too: %s\n\nIf the workspace exists, import it before "+
			"the next apply, or delete it on the server:\n\n  %s\n\n%s",
			sentence(workspaceFailure(cause)), name, sentence(workspaceFailure(err)), command, importCommandNote))
	case taken:
		return diag.NewErrorDiagnostic("The workspace already exists", fmt.Sprintf("A workspace named %q already "+
			"exists on the server. The provider does not take over a workspace it did not create. To manage this one, "+
			"import it:\n\n  %s\n\n%s", name, command, importCommandNote))
	default:
		return diag.NewErrorDiagnostic("The creation of the workspace was not confirmed", fmt.Sprintf("%s\n\nThe "+
			"server has a workspace named %q now. The provider cannot tell whether this request created it or "+
			"whether it was there before, and takes over nothing on a guess. If this run created it, import it, or "+
			"delete it on the server before the next apply:\n\n  %s\n\n%s",
			sentence(workspaceFailure(cause)), name, command, importCommandNote))
	}
}

func (r *workspaceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state workspaceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Reading is not kept for an administrator: a user with a role in the
	// workspace can plan a configuration that leaves it as it is.
	mlflow, _, diags := r.data.server(ctx, capability.Workspaces)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.Name.ValueString()
	workspace, err := mlflow.GetWorkspace(ctx, name)
	switch {
	case client.IsNotFound(err):
		// The server says, as an MLflow error about the workspace itself,
		// that it does not exist. Nothing else is taken for that.
		tflog.Info(ctx, "the workspace no longer exists and leaves the state", map[string]any{attrName: name})
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the workspace", workspaceFailure(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, workspaceState(workspace, state.DeleteMode))...)
}

// changeTo is the update that makes the workspace of the state the planned
// one: only what differs. A value that goes is sent as an empty text, which
// takes the artifact root away and leaves an empty description. Nothing
// else is ever in the request, so the trace archival configuration of a
// workspace, which the provider does not manage, stays as somebody set it.
func (m workspaceModel) changeTo(planned workspaceModel) (change client.WorkspaceChange, changes bool) {
	if !planned.Description.Equal(m.Description) {
		description := planned.Description.ValueString()
		change.Description, changes = &description, true
	}
	if !planned.DefaultArtifactRoot.Equal(m.DefaultArtifactRoot) {
		root := planned.DefaultArtifactRoot.ValueString()
		change.DefaultArtifactRoot, changes = &root, true
	}
	return change, changes
}

func (r *workspaceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state workspaceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, _, diags := r.data.server(ctx, capability.WorkspaceWrites)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(plan.refusals(ctx, state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.Name.ValueString()
	change, changes := state.changeTo(plan)
	if !changes {
		// Only the delete mode differs, which is a setting of the destroy
		// and of nothing on the server: the server refuses an update that
		// names nothing, and none is sent.
		state.DeleteMode = plan.DeleteMode
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
		return
	}
	err := mlflow.UpdateWorkspace(ctx, name, change)
	switch {
	case client.IsNotFound(err):
		resp.Diagnostics.AddError("Cannot change the workspace", sentence(workspaceFailure(err))+"\n\nThe workspace "+
			"was deleted on the server since the plan was made. Plan again: it will be planned to be created.")
		return
	case client.IsAmbiguousWrite(err):
		resp.Diagnostics.AddError("The change of the workspace was not confirmed", sentence(workspaceFailure(err))+
			"\n\nThe Terraform state was not changed. Apply again: an update sets values, so it does no harm when it "+
			"arrives twice.")
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot change the workspace", workspaceFailure(err))
		return
	}
	workspace, err := mlflow.GetWorkspace(ctx, name)
	if err != nil {
		resp.Diagnostics.AddError("The workspace was changed and could not be read", workspaceFailure(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, workspaceState(workspace, plan.DeleteMode))...)
}

// Delete removes the workspace, and with it what the delete mode says.
//
// The server counts as content whatever has a row in one of its tables, an
// experiment that is deleted and waits for `mlflow gc` included. That is
// what a destroy of mlflow_experiment leaves behind: without more, a
// configuration with a workspace and an experiment in it could be created
// and never destroyed. So RESTRICT is the provider's word, not the
// server's: see restricted.
func (r *workspaceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state workspaceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.WorkspaceWrites)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.Name.ValueString()
	if name == client.DefaultWorkspace {
		resp.Diagnostics.AddError(defaultStaysSummary, defaultStays)
		return
	}
	doomed := doomedWorkspace{mlflow: mlflow, info: info, name: name}
	switch modeOf(state.DeleteMode) {
	case deleteModeCascade:
		resp.Diagnostics.Append(doomed.withContent(ctx, client.WorkspaceCascade)...)
	case deleteModeSetDefault:
		resp.Diagnostics.Append(doomed.withContent(ctx, client.WorkspaceSetDefault)...)
	default:
		resp.Diagnostics.Append(doomed.restricted(ctx)...)
	}
	if !resp.Diagnostics.HasError() {
		// A destroy ends with the workspace gone or with an error. The roles
		// of the workspace went with it, in every mode: see deletedRole.
		r.data.workspaceDeleted(name)
	}
}

// doomedWorkspace is a workspace that a destroy is about to delete.
type doomedWorkspace struct {
	mlflow *client.Client
	info   capability.ServerInfo
	name   string
}

// look asks what the workspace holds.
func (d doomedWorkspace) look(ctx context.Context) (workspaceContent, error) {
	return lookInto(ctx, d.mlflow.InWorkspace(d.name), d.info)
}

// removal is what became of a workspace that a destroy asked the server to
// delete.
type removal int

const (
	// stays: the workspace is there, or nobody knows.
	stays removal = iota
	// removed: the workspace is gone, and this delete is what took it.
	removed
	// absent: the server had no such workspace. Somebody deleted it in
	// between, which is what the destroy wanted, and nothing can be said
	// of what it held or of what became of that.
	absent
)

// remove sends the delete and reports what became of the workspace. A
// delete whose answer was lost is not reported before the server was asked:
// a workspace that is gone then is taken for one that this delete removed.
// The client sends the delete once, also after MLflow's own 503, which can
// follow a delete that was applied: a second one would be answered as for
// a workspace that was never there, and the destroy would say nothing of
// what the first took along.
func (d doomedWorkspace) remove(
	ctx context.Context, mode client.WorkspaceDeleteMode,
) (outcome removal, failure string, err error) {
	err = d.mlflow.DeleteWorkspace(ctx, d.name, mode)
	switch {
	case err == nil:
		return removed, "", nil
	case client.IsNotFound(err):
		return absent, "", nil
	case !client.IsAmbiguousWrite(err):
		return stays, workspaceFailure(err), err
	}
	switch _, readErr := d.mlflow.GetWorkspace(ctx, d.name); {
	case client.IsNotFound(readErr):
		return removed, "", nil
	case readErr != nil:
		return stays, fmt.Sprintf("%s\n\nWhether the workspace is deleted is not known, because reading it failed too: %s",
			sentence(workspaceFailure(err)), workspaceFailure(readErr)), err
	default:
		return stays, sentence(workspaceFailure(err)) + "\n\nThe workspace is still there.", err
	}
}

const cannotDeleteWorkspace = "Cannot delete the workspace"

// modeOfTheState ends every error that names a delete mode as the way on.
// A destroy reads the mode from the state, and a replacement is planned
// from the configuration as a whole: with another name in it, an apply of
// the new mode is the same replacement again, whose destroy still finds
// the mode from before in the state.
const modeOfTheState = "A destroy reads delete_mode from the Terraform state, so the mode has to be applied before " +
	"the destroy, while name is still the name of this workspace. If this destroy is the first half of a " +
	"replacement, because name changed, put the name from before back into the configuration, set delete_mode, " +
	"apply, and change the name after that."

// setDeleteMode ends the error of a destroy that RESTRICT refused.
const setDeleteMode = "Nothing was changed.\n\nRemove what the workspace holds, or say what is to become of it: set " +
	"delete_mode on this resource, apply, and destroy again. \"SET_DEFAULT\" moves everything to the workspace " +
	"\"default\", and \"CASCADE\" deletes everything for good.\n\n" + modeOfTheState

// restricted destroys a workspace that holds nothing a user would miss, and
// refuses any other with a sentence that says what is there.
//
// The server's own RESTRICT is asked first: it counts every table, also the
// ones the provider does not know, and deletes a workspace that is empty.
// When it refuses, the provider looks for itself. A workspace in which all
// there is are the leftovers of destroys, experiments that hold nothing and
// webhooks that the server keeps after their delete, is deleted with the
// server's SET_DEFAULT, which moves them to the default workspace. Of the
// two modes that delete such a workspace, it is the one that cannot lose
// data: what somebody writes into the workspace between the look and the
// delete is moved too, where CASCADE would delete it for good.
func (d doomedWorkspace) restricted(ctx context.Context) diag.Diagnostics {
	var diags diag.Diagnostics
	outcome, failure, err := d.remove(ctx, client.WorkspaceRestrict)
	if outcome != stays {
		return diags
	}
	if !client.IsInvalidState(err) {
		diags.AddError(cannotDeleteWorkspace, failure)
		return diags
	}
	content, lookErr := d.look(ctx)
	switch {
	case lookErr != nil:
		diags.AddError(cannotDeleteWorkspace, fmt.Sprintf("The MLflow server does not delete the workspace %q, because "+
			"it is not empty, and delete_mode is %s. The provider then asked the server what the workspace holds, and "+
			"that failed: %s\n\n%s", d.name, deleteModeRestrict, sentence(workspaceFailure(lookErr)), setDeleteMode))
	case content.leftOvers(client.NonEmptyTable(err)):
		diags.Append(d.moveLeftOvers(ctx, content)...)
	case content.empty():
		diags.AddError(cannotDeleteWorkspace, fmt.Sprintf("The MLflow server does not delete the workspace %q, because "+
			"it is not empty, and delete_mode is %s. The provider found nothing in it among what it asks for, which "+
			"is %s%s. The server said: %s\n\n%s",
			d.name, deleteModeRestrict, listedKinds, notListed(content), sentence(failure), setDeleteMode))
	default:
		diags.AddError("The workspace is not empty", fmt.Sprintf("The workspace %q holds %s%s, and delete_mode is %s. %s",
			d.name, content, notListed(content), deleteModeRestrict, setDeleteMode))
	}
	return diags
}

// notListed says, at the end of a list of what a workspace holds, what the
// provider could not ask for.
func notListed(content workspaceContent) string {
	if len(content.unlisted) == 0 {
		return ""
	}
	return ". It could not ask for " + strings.Join(content.unlisted, ", and for ")
}

// moveLeftOvers deletes a workspace that holds nothing but what destroys
// left behind, and says where that went.
//
// The move can be refused. The server moves nothing while something of the
// workspace has a name that is taken in the default workspace, and it
// compares the names of deleted webhooks too, on both sides: a webhook that
// was deleted here under its name stands against every webhook of that name
// there, and stays in the way of the next one once it was moved. A destroy
// of mlflow_webhook gives the webhook a name of its own first, so this is
// about a webhook that somebody else deleted, or a release of the provider
// that did not do that yet. Then nothing is left that deletes the workspace
// without deleting for good, and the provider does not choose that by
// itself: the error names the mode that does.
func (d doomedWorkspace) moveLeftOvers(ctx context.Context, content workspaceContent) diag.Diagnostics {
	var diags diag.Diagnostics
	outcome, failure, err := d.remove(ctx, client.WorkspaceSetDefault)
	switch {
	case outcome == absent:
		// Deleted by somebody since the look: nothing was moved by this.
	case outcome == removed:
		diags.AddWarning("What destroys left in the workspace was moved to the default workspace", fmt.Sprintf(
			"The provider found nothing in the workspace %q but %s. MLflow keeps a deleted experiment until `mlflow gc` "+
				"removes it, and a deleted webhook for good, and does not delete a workspace that has either. So the "+
				"provider had the server move them to the workspace \"default\" and delete the workspace, with the "+
				"delete mode %s: they are deleted there as they were here, and hold nothing. The roles of the "+
				"workspace are gone with it.\n\nThe provider asked for %s. Whatever else this server keeps in a "+
				"workspace was moved as well.",
			d.name, content.leftOversText(), deleteModeSetDefault, listedKinds))
	case client.IsInvalidState(err):
		diags.AddError(cannotDeleteWorkspace, fmt.Sprintf("The provider found nothing in the workspace %q but %s. It "+
			"does not delete those for good by itself, and asked the server to move them to the workspace \"default\" "+
			"and delete the workspace. The server refused: %s\n\nThe server moves nothing while a name of the one "+
			"workspace is taken in the other, and it compares the names of deleted webhooks too, on both sides: a "+
			"webhook that it names and that no list shows is one that was deleted. Nothing was changed.\n\nTo delete "+
			"the workspace with what is left in it, set delete_mode = %q on this resource, apply, and destroy again. "+
			"That deletes for good whatever the workspace holds at that moment.\n\n%s",
			d.name, content.leftOversText(), sentence(failure), deleteModeCascade, modeOfTheState))
	default:
		diags.AddError(cannotDeleteWorkspace, failure)
	}
	return diags
}

// withContent deletes a workspace in a mode that takes its content along,
// and says in a warning what that was: asked before the delete, because
// the server no longer knows afterwards. A look that fails does not stop
// the delete the configuration asked for; the warning then says that
// nobody knows what went.
func (d doomedWorkspace) withContent(ctx context.Context, mode client.WorkspaceDeleteMode) diag.Diagnostics {
	var diags diag.Diagnostics
	content, lookErr := d.look(ctx)
	switch outcome, failure, err := d.remove(ctx, mode); {
	case outcome == absent:
		// The workspace was gone before this delete, which took nothing.
		return diags
	case outcome == stays && mode == client.WorkspaceSetDefault && client.IsInvalidState(err):
		diags.AddError(cannotDeleteWorkspace, d.namesTaken(ctx, content, lookErr, failure))
		return diags
	case outcome == stays:
		diags.AddError(cannotDeleteWorkspace, failure)
		return diags
	}
	fate, summary := "was deleted with it, for good", "What the workspace held was deleted"
	if mode == client.WorkspaceSetDefault {
		fate, summary = "was moved to the workspace \"default\"", "What the workspace held was moved to the default workspace"
	}
	switch {
	case lookErr != nil:
		diags.AddWarning(summary, fmt.Sprintf("The workspace %q was deleted with the delete mode %s: whatever it held "+
			"%s. What that was is not known, because the provider could not ask before the delete: %s",
			d.name, mode, fate, sentence(workspaceFailure(lookErr))))
	case !content.empty() || len(content.unlisted) > 0:
		held := "nothing among what the provider asks for"
		if !content.empty() {
			held = content.String()
		}
		diags.AddWarning(summary, fmt.Sprintf("The workspace %q held %s%s. It was deleted with the delete mode %s, and "+
			"what it held %s. The roles of the workspace are gone with it.",
			d.name, held, notListed(content), mode, fate))
	}
	return diags
}

// namesTaken is the error for a move to the default workspace that the
// server refused. It refuses when something of the workspace has a name
// that is taken in the default workspace, and says so in other words from
// release to release, for a gateway secret in those of its database. So
// the provider compares the names itself and repeats nothing: it has the
// content of the workspace, and asks for that of the default one.
func (d doomedWorkspace) namesTaken(
	ctx context.Context, content workspaceContent, lookErr error, failure string,
) string {
	refused := fmt.Sprintf("The MLflow server refuses to move what the workspace %q holds to the workspace "+
		"\"default\", as it does when a name of the one is taken in the other. Nothing was changed.", d.name)
	const wayOut = "Rename or remove one of each pair, or delete the workspace with what it holds: delete_mode = " +
		"\"CASCADE\".\n\n" + modeOfTheState
	if lookErr != nil {
		return fmt.Sprintf("%s The provider could not ask what the workspace holds: %s\n\n%s",
			refused, sentence(workspaceFailure(lookErr)), wayOut)
	}
	inDefault, err := lookInto(ctx, d.mlflow.InWorkspace(client.DefaultWorkspace), d.info)
	if err != nil {
		return fmt.Sprintf("%s The provider then asked what the workspace \"default\" holds, to name what is taken, "+
			"and that failed: %s\n\n%s", refused, sentence(workspaceFailure(err)), wayOut)
	}
	if taken := content.takenIn(inDefault); taken != "" {
		return fmt.Sprintf("%s Both workspaces have: %s.\n\n%s", refused, taken, wayOut)
	}
	return fmt.Sprintf("%s The provider found no name that both workspaces have among what it asks for, which is "+
		"%s. The server said: %s\n\nA webhook that the server names and no list shows is one that was deleted: the "+
		"server keeps those, and compares their names too. %s",
		refused, listedKinds, sentence(failure), wayOut)
}

// ImportState takes the name of a workspace. A workspace is in no
// workspace, so the id has no part in front of a slash.
func (r *workspaceResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	if !validWorkspaceName(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected the name of the workspace, such as team-a; got %q. A workspace is not in a "+
				"workspace: its import ID is its name alone, without a workspace and a slash in front. The name %s.",
				req.ID, workspaceName{}.Description(ctx)))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrName), req.ID)...)
	// The mode exists only in Terraform; an imported workspace gets its
	// default, so that a configuration without it plans nothing.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrDeleteMode), deleteModeRestrict)...)
}
