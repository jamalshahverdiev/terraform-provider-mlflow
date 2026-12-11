package provider

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*experimentResource)(nil)
	_ resource.ResourceWithImportState = (*experimentResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*experimentResource)(nil)
)

// The attributes of an experiment that the code names more than once.
const (
	attrID               = "id"
	attrName             = "name"
	attrArtifactLocation = "artifact_location"
	attrTags             = "tags"
	attrForceDestroy     = "force_destroy"
	attrLifecycleStage   = "lifecycle_stage"
	attrCreationTime     = "creation_time"
)

type experimentResource struct {
	data *providerData
}

func newExperimentResource() resource.Resource {
	return &experimentResource{}
}

type experimentModel struct {
	ID               types.String `tfsdk:"id"`
	Name             types.String `tfsdk:"name"`
	ArtifactLocation types.String `tfsdk:"artifact_location"`
	Tags             types.Map    `tfsdk:"tags"`
	ForceDestroy     types.Bool   `tfsdk:"force_destroy"`
	Workspace        types.String `tfsdk:"workspace"`
	LifecycleStage   types.String `tfsdk:"lifecycle_stage"`
	CreationTime     types.Int64  `tfsdk:"creation_time"`
}

func (r *experimentResource) Metadata(
	_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_experiment"
}

func (r *experimentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An MLflow experiment, the container of runs and traces. Destroying one renames it " +
			"and marks it as deleted, which is all MLflow offers, and is refused while the experiment holds runs, " +
			"traces or logged models unless `force_destroy` is set; a change of `artifact_location` or " +
			"`workspace` replaces the experiment in the same way.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "The `experiment_id` the server gave the experiment, a number in a string. " +
					"It is what `terraform import` takes.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Name of the experiment, unique in its workspace and "+
					"case-sensitive. 1 to %d characters: MLflow itself lets longer names pass, and a server on "+
					"PostgreSQL or MySQL then fails to store them. Changing it renames the experiment.",
					maxExperimentNameLength),
				// Characters, as MLflow and its database count them, not bytes.
				Validators: []validator.String{stringvalidator.UTF8LengthBetween(1, maxExperimentNameLength)},
			},
			attrArtifactLocation: schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Where the artifacts of the experiment's runs are stored, such as " +
					"`s3://bucket/prefix`. Unset, the server chooses, and the attribute shows what it chose. " +
					"MLflow cannot change the location of an existing experiment, so **changing the value " +
					"replaces the experiment**: the old one is destroyed as described above, and the new one " +
					"starts without runs. Removing the attribute from the configuration changes nothing. The " +
					"value must be a URI with a scheme or an absolute path, because the server stores a relative " +
					"path as a path under its own working directory; the scheme `file` has to be in lower case. " +
					"A server that runs with workspaces decides the location itself and refuses the attribute, " +
					"so setting it there is an error.",
				Validators: []validator.String{artifactLocation{}},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			attrTags: schema.MapAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: fmt.Sprintf("Tags of the experiment. Terraform manages every tag whose key "+
					"does not start with `mlflow.`: a tag of that kind that is added on the server shows as "+
					"drift and is removed. Keys that start with `mlflow.` belong to MLflow and its UI, for "+
					"example `mlflow.note.content`, the description shown in the UI: such a tag is managed only "+
					"when it is in the configuration, and is otherwise left alone and not shown. After an "+
					"import, a `mlflow.` tag of the configuration is therefore planned as an addition once. "+
					"Keys have 1 to %d characters, of letters, digits and `_-. :/`; values at most %d "+
					"characters, the limit of the oldest supported MLflow release. An empty value is kept; a "+
					"value that is null is an error, because MLflow has no tag without a value.",
					maxTagKeyLength, maxTagValueLength),
				Validators: []validator.Map{
					// A null element passes the validators of the values, and
					// the apply would fail on it with an error of the framework.
					mapvalidator.NoNullValues(),
					mapvalidator.KeysAre(tagKey{}),
					mapvalidator.ValueStringsAre(stringvalidator.UTF8LengthAtMost(maxTagValueLength)),
				},
			},
			attrForceDestroy: schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				MarkdownDescription: "Whether the experiment may be destroyed, or replaced, while it holds runs, " +
					"traces or logged models. Defaults to `false`: the provider then refuses, and says what it " +
					"found. Deleted runs count too, because they come back when the experiment is restored. " +
					"Nothing else is looked for: what an experiment holds besides, such as registered scorers, " +
					"is removed with it by `mlflow gc` whatever this says. The value is read from the state when " +
					"the experiment is destroyed, so set it to `true` and apply before the destroy.",
			},
			attrWorkspace: schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Workspace the experiment lives in, on a server that runs with workspaces. " +
					"Unset, it is the workspace of the provider configuration, or the server's `default` " +
					"workspace. The state keeps the workspace, and the experiment is always read and changed " +
					"there, whatever the provider is configured for at that moment. An experiment cannot move: " +
					"**a change of this attribute, or of the provider's workspace while this attribute is " +
					"unset, replaces the experiment**, which destroys it in the old workspace as described " +
					"above and creates an empty one in the new. Setting the attribute for a server without " +
					"workspaces is an error; there it shows what the server reports, `default`.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			attrLifecycleStage: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "`active`, or `deleted` when the experiment was deleted on the server and " +
					"can still be restored. The plan always shows `active`: applying it restores a deleted " +
					"experiment.",
				PlanModifiers: []planmodifier.String{plansActive{}},
			},
			attrCreationTime: schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "When the experiment was created, in milliseconds since the Unix epoch. " +
					"The provider also uses it to recognise its experiment: a server on SQLite gives the id of an " +
					"experiment that was removed for good to the next new one, and an id that suddenly belongs " +
					"to an experiment with another creation time is treated as an experiment that is gone.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *experimentResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan settles what only the server can tell: whether there are
// workspaces at all, and with them which workspace an experiment without
// one in its configuration belongs to.
func (r *experimentResource) ModifyPlan(
	ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse,
) {
	if req.Plan.Raw.IsNull() || !r.data.configured() {
		// A destroy plans nothing. Without a client the provider block
		// waits for values of this apply, and the workspace stays open.
		return
	}
	var config experimentModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if req.State.Raw.IsNull() {
		// An experiment that is yet to be created may belong to a server
		// that the same apply starts. Terraform plans it once more during
		// the apply, right before the create, and everything below is
		// settled then.
		if err := r.data.unanswered(ctx); err != nil {
			resp.Diagnostics.AddWarning("The MLflow server does not answer yet",
				fmt.Sprintf("%s.\n\nThe plan goes on without the server, which may be one that this apply starts: "+
					"the workspace of the experiment is known after the apply, and what the server refuses of "+
					"this configuration is reported when the experiment is created.", err))
			return
		}
	}
	mlflow, info, diags := r.data.server(ctx, capability.Tracking)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !info.WorkspacesEnabled {
		if isSet(config.Workspace) {
			resp.Diagnostics.AddAttributeError(path.Root(attrWorkspace), "The server runs without workspaces",
				fmt.Sprintf("workspace is set to %q, and the MLflow server at %s runs without workspaces. Remove "+
					"the attribute, or start the server with --enable-workspaces.",
					config.Workspace.ValueString(), mlflow.TrackingURI()))
		}
		return
	}
	if isSet(config.ArtifactLocation) {
		resp.Diagnostics.AddAttributeError(path.Root(attrArtifactLocation),
			"The server chooses the artifact location",
			fmt.Sprintf("The MLflow server at %s runs with workspaces. It then stores the artifacts of every "+
				"experiment under the artifact root of its workspace and refuses an artifact_location of the "+
				"experiment's own. Remove the attribute.", mlflow.TrackingURI()))
	}
	if !config.Workspace.IsNull() {
		return
	}
	// Nothing in the configuration: the experiment belongs where the
	// provider works. When the state says otherwise, the provider was
	// pointed at another workspace since the experiment was created. The
	// experiment is still where it was, so that is a replacement, shown in
	// the plan, and never a reason to look for it in the new workspace,
	// find nothing and call it gone.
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
	// A replacement destroys the experiment where it is and creates one
	// where the provider works now. Nobody wrote this one into the
	// resource: it follows from the provider's workspace alone, for every
	// experiment that names none. A workspace the server does not have is
	// then a misspelt one, and the apply would destroy them all and create
	// nothing. A workspace that the resource names itself is not asked
	// for: it may be one that the same apply creates.
	if client.IsWorkspaceMissing(mlflow.PingWorkspace(ctx)) {
		resp.Diagnostics.AddError("The workspace of the provider does not exist",
			fmt.Sprintf("The provider is configured for the workspace %q, which the MLflow server at %s does not "+
				"have. This experiment lives in the workspace %q and names none in its configuration, so the "+
				"plan would replace it: destroy it where it is, and fail to create it in a workspace that does "+
				"not exist.\n\nCorrect the workspace of the provider, which is its workspace attribute or the "+
				"MLFLOW_WORKSPACE environment variable. To keep the experiment where it is whatever the "+
				"provider works in, set workspace = %q on the resource.",
				effective.ValueString(), mlflow.TrackingURI(), kept.ValueString(), kept.ValueString()))
	}
}

func (r *experimentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan experimentModel
	var configured types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Tracking)
	resp.Diagnostics.Append(diags...)
	tags := tagsOf(ctx, plan.Tags, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, plan.Workspace)
	origin := namedOrProvider(configured, workspaceOfResource)
	name := plan.Name.ValueString()

	// An artifact location that is not known is one the configuration
	// leaves to the server: it reads as empty, which the API takes as unset.
	id, err := scoped.CreateExperiment(ctx, name, plan.ArtifactLocation.ValueString(), tags)
	if err != nil {
		resp.Diagnostics.Append(createFailure(ctx, scoped, info, name, err, origin))
		return
	}
	experiment, err := scoped.GetExperiment(ctx, id)
	if err != nil {
		// The experiment exists. Without it in the state the next apply
		// would be told that its own experiment is in the way.
		resp.Diagnostics.Append(resp.State.Set(ctx, createdUnread(plan, id))...)
		resp.Diagnostics.AddError("The experiment was created and could not be read",
			fmt.Sprintf("The experiment %q was created with the id %s, and reading it back failed: %s\n\n"+
				"It is in the Terraform state. Terraform marks a resource whose creation ended with an error "+
				"as tainted and plans to replace it; `terraform untaint` keeps it instead.",
				name, id, explain(err, origin)))
		return
	}
	state, diags := experimentState(ctx, experiment, plan.Tags, plan.ForceDestroy)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	if wanted := plan.ArtifactLocation; isSet(wanted) && wanted.ValueString() != experiment.ArtifactLocation {
		resp.Diagnostics.AddAttributeError(path.Root(attrArtifactLocation), "The server stored another location",
			fmt.Sprintf("The experiment %q was created with the id %s, but the server stored the artifact "+
				"location %q instead of %q, and the location of an experiment cannot be changed. Set "+
				"artifact_location to the value the server stored, or to one it keeps as it is.",
				name, id, experiment.ArtifactLocation, wanted.ValueString()))
	}
}

// createdUnread is the state of an experiment that was created and could
// not be read back: what was planned, the id, and nothing the server would
// have had to tell.
func createdUnread(plan experimentModel, id string) experimentModel {
	state := plan
	state.ID = types.StringValue(id)
	state.CreationTime = types.Int64Null()
	if state.ArtifactLocation.IsUnknown() {
		state.ArtifactLocation = types.StringNull()
	}
	if state.Workspace.IsUnknown() {
		state.Workspace = types.StringNull()
	}
	return state
}

// createFailure turns the error of a create into a diagnostic. Two kinds
// of error leave open what the server holds, and for both the holder of
// the name is looked up first: a name that is taken, where the answer does
// not say by what, and a write whose answer was lost, where the experiment
// may have been created all the same.
//
// MLflow says that a name is taken in the words of its database. They are
// never repeated: the diagnostic is what the lookup found, or that it
// found nothing.
func createFailure(
	ctx context.Context, scoped *client.Client, info capability.ServerInfo, name string, cause error,
	origin workspaceOrigin,
) diag.Diagnostic {
	const summary = "Cannot create the experiment"
	taken, ambiguous := client.IsAlreadyExists(cause), client.IsAmbiguousWrite(cause)
	if !taken && !ambiguous {
		return diag.NewErrorDiagnostic(summary, explain(cause, origin))
	}
	holder, err := scoped.GetExperimentByName(ctx, name)
	switch {
	case client.IsNotFound(err) && ambiguous:
		return diag.NewErrorDiagnostic(summary, cause.Error()+".\n\nThe server holds no experiment named "+
			fmt.Sprintf("%q, so the request was not applied. Apply again.", name))
	case client.IsNotFound(err):
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that an experiment named %q "+
			"already exists, and holds none of that name when it is asked for it: the experiment may have been "+
			"removed in between. Apply again.", name))
	case err != nil && taken:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that an experiment named %q "+
			"already exists. The provider then looked for it, to say how to import it, and that failed: %s",
			name, explain(err, origin)))
	case err != nil:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe provider then looked for the experiment "+
			"that holds the name %q, and that failed too: %s", explain(cause, origin), name, err))
	}
	command := importCommand(experimentImportID(info, holder))
	deleted := holder.LifecycleStage == client.StageDeleted
	switch {
	case ambiguous:
		stage := ""
		if deleted {
			stage = ", which is deleted"
		}
		return diag.NewErrorDiagnostic("The creation of the experiment was not confirmed", fmt.Sprintf(
			"%s.\n\nThe server now holds an experiment named %q with the id %s%s. The provider cannot tell "+
				"whether this request created it or it was there before, and takes over nothing on a guess. "+
				"If it is the one this run asked for, import it:\n\n  %s\n\n%s",
			cause, name, holder.ID, stage, command, importCommandNote))
	case deleted:
		return diag.NewErrorDiagnostic("The name belongs to a deleted experiment", fmt.Sprintf(
			"An experiment named %q exists with the id %s and is deleted. MLflow keeps a deleted experiment, "+
				"and with it its name, until it is removed for good.\n\nTo manage that experiment here, import "+
				"it:\n\n  %s\n\n%s The next apply restores it; "+
				"`mlflow experiments restore --experiment-id %s` on the server does the same before the "+
				"import.\n\nTo free the name instead, remove the experiment for good on the server with "+
				"`mlflow gc --experiment-ids %s`, which also removes its runs and their artifacts, and apply "+
				"again.", name, holder.ID, command, importCommandNote, holder.ID, holder.ID))
	default:
		return diag.NewErrorDiagnostic("The experiment already exists", fmt.Sprintf(
			"An experiment named %q already exists with the id %s. The provider does not take over an "+
				"experiment it did not create. To manage it here, import it:\n\n  %s\n\n%s Otherwise choose "+
				"another name.", name, holder.ID, command, importCommandNote))
	}
}

func (r *experimentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state experimentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Tracking)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// In the workspace the state keeps, not in the one the provider is
	// configured for today: looked for elsewhere, the experiment would
	// read as gone.
	experiment, err := inWorkspace(mlflow, info, state.Workspace).GetExperiment(ctx, state.ID.ValueString())
	origin := workspaceOfState
	if state.Name.IsNull() {
		// Only an import leaves the name open: this is the read that
		// completes it, and nothing is kept in the state when it fails.
		origin = namedOrProvider(state.Workspace, workspaceOfImportID)
	}
	switch {
	case client.IsNotFound(err):
		// The server says, as an MLflow error about the experiment itself,
		// that it does not exist. Nothing else is taken for that: not a 404
		// page, not a refusal, not a workspace that is missing.
		tflog.Info(ctx, "the experiment no longer exists and leaves the state", map[string]any{attrID: state.ID})
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the experiment", explain(err, origin))
		return
	}
	if isAnotherExperiment(state, experiment) {
		tflog.Info(ctx, "the id belongs to another experiment now, so the one in the state is gone", map[string]any{
			attrID: state.ID, "creation_time_in_state": state.CreationTime, "creation_time_on_server": experiment.CreationTime,
		})
		resp.State.RemoveResource(ctx)
		return
	}
	next, diags := experimentState(ctx, experiment, state.Tags, state.ForceDestroy)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

// isAnotherExperiment reports that the id of the state now belongs to an
// experiment the provider did not put there. A server on SQLite gives the
// highest id again once its experiment was removed for good; the creation
// time tells the two apart. A state without one comes from an import and
// accepts what it finds.
func isAnotherExperiment(state experimentModel, onServer client.Experiment) bool {
	return !state.CreationTime.IsNull() && !state.CreationTime.IsUnknown() &&
		state.CreationTime.ValueInt64() != onServer.CreationTime
}

// experimentState is the state for an experiment as the server returned
// it. declared and forceDestroy are the two things the server does not
// know: which tags of MLflow's own namespace the configuration manages,
// and the switch for the destroy.
func experimentState(
	ctx context.Context, experiment client.Experiment, declared types.Map, forceDestroy types.Bool,
) (experimentModel, diag.Diagnostics) {
	tags, diags := managedTags(ctx, experiment.Tags, declared)
	return experimentModel{
		ID:               types.StringValue(experiment.ID),
		Name:             types.StringValue(experiment.Name),
		ArtifactLocation: types.StringValue(experiment.ArtifactLocation),
		Tags:             tags,
		ForceDestroy:     forceDestroy,
		Workspace:        types.StringValue(experiment.Workspace),
		LifecycleStage:   types.StringValue(experiment.LifecycleStage),
		CreationTime:     types.Int64Value(experiment.CreationTime),
	}, diags
}

// tagsOf reads a map of tags; one that is null has none.
func tagsOf(ctx context.Context, value types.Map, diags *diag.Diagnostics) map[string]string {
	tags := map[string]string{}
	if !value.IsNull() && !value.IsUnknown() {
		diags.Append(value.ElementsAs(ctx, &tags, false)...)
	}
	return tags
}

func (r *experimentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state experimentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Tracking)
	resp.Diagnostics.Append(diags...)
	wanted := tagsOf(ctx, plan.Tags, &resp.Diagnostics)
	previous := tagsOf(ctx, state.Tags, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()

	// What the server holds decides what is sent, not what the state
	// remembers: only a read tells a deleted experiment from an active one,
	// and every write to a deleted one fails.
	current, err := scoped.GetExperiment(ctx, id)
	if err == nil && isAnotherExperiment(state, current) {
		resp.Diagnostics.AddError("The experiment was replaced on the server",
			fmt.Sprintf("The id %s now belongs to another experiment, %q, created at another time: the "+
				"experiment of this resource was removed for good and the server gave its id away. Nothing was "+
				"changed. Plan again: the experiment will be planned to be created.", id, current.Name))
		return
	}
	if err != nil {
		detail := explain(err, workspaceOfState)
		if client.IsNotFound(err) {
			detail += ".\n\nThe experiment was removed on the server since the plan was made. Plan again: it " +
				"will be planned to be created."
		}
		resp.Diagnostics.AddError("Cannot read the experiment", detail)
		return
	}

	changed := false
	if current.LifecycleStage == client.StageDeleted {
		if err := scoped.RestoreExperiment(ctx, id); err != nil {
			resp.Diagnostics.AddError("Cannot restore the experiment", explain(err, workspaceOfState))
			return
		}
		changed = true
	}
	if name := plan.Name.ValueString(); name != current.Name {
		if err := scoped.RenameExperiment(ctx, id, name); err != nil {
			resp.Diagnostics.Append(renameFailure(ctx, scoped, id, name, err))
			return
		}
		changed = true
	}
	tagsChanged, err := writeTags(ctx, scoped, id, current.Tags, wanted, previous)
	if err != nil {
		resp.Diagnostics.AddError("Cannot change the tags of the experiment", explain(err, workspaceOfState))
		return
	}
	if changed || tagsChanged {
		current, err = scoped.GetExperiment(ctx, id)
		if err != nil {
			resp.Diagnostics.AddError("The experiment was changed and could not be read",
				explain(err, workspaceOfState))
			return
		}
	}
	next, diags := experimentState(ctx, current, plan.Tags, plan.ForceDestroy)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

// renameFailure turns the error of a rename into a diagnostic. MLflow
// answers a name that is taken with the error of its database, under a
// code it uses for other failures too, so the provider asks who holds the
// name instead of reading the message, and repeats nothing of it: the
// diagnostic is what the lookup found, or that it found nothing. Only an
// experiment that is in the state is renamed.
func renameFailure(ctx context.Context, scoped *client.Client, id, name string, cause error) diag.Diagnostic {
	const summary = "Cannot rename the experiment"
	if !client.IsBadRequest(cause) {
		return diag.NewErrorDiagnostic(summary, explain(cause, workspaceOfState))
	}
	holder, err := scoped.GetExperimentByName(ctx, name)
	switch {
	case client.IsNotFound(err), err == nil && holder.ID == id:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf(
			"The database of the MLflow server refused to rename the experiment %s to %q, and no other "+
				"experiment holds that name. The name itself is then what the database does not take, for "+
				"example because it is too long for its column.", id, name))
	case err != nil:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf(
			"The database of the MLflow server refused to rename the experiment %s to %q, as it does when "+
				"another experiment holds the name. The provider then looked for that experiment, and that "+
				"failed: %s", id, name, explain(err, workspaceOfState)))
	case holder.LifecycleStage == client.StageDeleted:
		return diag.NewErrorDiagnostic("The name is in use", fmt.Sprintf(
			"The experiment %s cannot be renamed to %q: that name belongs to the experiment %s, which is "+
				"deleted. MLflow keeps a deleted experiment, and with it its name, until it is removed for good "+
				"with `mlflow gc --experiment-ids %s`. Choose another name, or remove that experiment.",
			id, name, holder.ID, holder.ID))
	}
	return diag.NewErrorDiagnostic("The name is in use", fmt.Sprintf(
		"The experiment %s cannot be renamed to %q: that name belongs to the experiment %s. Choose another name.",
		id, name, holder.ID))
}

// writeTags brings the tags Terraform manages to what is wanted, with one
// call for each key that differs on the server and none for the others. A
// key is removed when Terraform answers for it and it is not wanted any
// more: every key outside MLflow's namespace, and inside it the keys the
// last state held.
func writeTags(
	ctx context.Context, scoped *client.Client, id string, onServer, wanted, previous map[string]string,
) (changed bool, err error) {
	// In the order of the keys, so that two runs send the same requests.
	for _, key := range slices.Sorted(maps.Keys(wanted)) {
		value := wanted[key]
		if existing, found := onServer[key]; found && existing == value {
			continue
		}
		if err := scoped.SetExperimentTag(ctx, id, key, value); err != nil {
			return changed, err
		}
		changed = true
	}
	for _, key := range slices.Sorted(maps.Keys(onServer)) {
		_, keep := wanted[key]
		_, managedBefore := previous[key]
		if keep || (strings.HasPrefix(key, systemTagPrefix) && !managedBefore) {
			continue
		}
		// A tag that somebody removed in between is as gone as it should be.
		if err := scoped.DeleteExperimentTag(ctx, id, key); err != nil && !client.IsNotFound(err) {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

func (r *experimentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state experimentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Tracking)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()

	// The delete call answers "not found" for an experiment that is deleted
	// already and for one that is gone, and the rename before it fails on
	// a deleted one. Only a read tells where the experiment stands.
	current, err := scoped.GetExperiment(ctx, id)
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Cannot read the experiment", explain(err, workspaceOfState))
		return
	}
	if destroyed(state, current, err) {
		return
	}
	if !state.ForceDestroy.ValueBool() {
		// A deleted experiment answers these questions as an active one
		// does, so a refusal leaves it as it was found.
		if held := r.holds(ctx, scoped, id, &resp.Diagnostics); held != "" {
			resp.Diagnostics.AddError("The experiment holds data",
				fmt.Sprintf("The experiment %q holds at least one %s and force_destroy is false. Destroying the "+
					"experiment (id %s), which a replacement does too, marks it and all of its runs as deleted, "+
					"and `mlflow gc` then removes them and their artifacts for good. Nothing was changed.\n\n"+
					"To destroy it all the same, set force_destroy = true, apply, and destroy again.",
					current.Name, held, id))
		}
		if resp.Diagnostics.HasError() {
			return
		}
	}
	restored := ""
	if current.LifecycleStage == client.StageDeleted {
		// Somebody deleted it on the server, under its name, where it would
		// keep the name for ever: a replacement would then destroy this
		// experiment and fail to create the next one. A deleted experiment
		// cannot be renamed, so it is restored first and destroyed like
		// any other.
		if err := scoped.RestoreExperiment(ctx, id); err != nil {
			resp.Diagnostics.AddError("Cannot restore the experiment",
				fmt.Sprintf("The experiment %s was deleted on the server and still holds its name, %q. To free "+
					"the name, a destroy restores such an experiment, renames it and deletes it again, and the "+
					"restore failed: %s", id, current.Name, explain(err, workspaceOfState)))
			return
		}
		restored = " It had been deleted on the server before this destroy, and the provider restored it in " +
			"order to rename it."
	}
	name := current.Name
	if !isTombstone(name, id) {
		name = tombstoneName(current.Name, id)
		if err := scoped.RenameExperiment(ctx, id, name); err != nil {
			failure := renameFailure(ctx, scoped, id, name, err)
			if restored != "" {
				failure = diag.NewErrorDiagnostic(failure.Summary(),
					failure.Detail()+"\n\nThe experiment is active now."+restored)
			}
			resp.Diagnostics.Append(failure)
			return
		}
	}
	// An experiment that went away between the read and this call is what
	// the destroy wanted, and so is one that the call found deleted.
	err = scoped.DeleteExperiment(ctx, id)
	if err == nil || client.IsNotFound(err) {
		return
	}
	// The fate of a write that was not answered is not reported before the
	// server was asked: the next destroy would otherwise be told that
	// somebody else deleted the experiment this one deleted.
	fate := "The experiment is still active."
	if client.IsAmbiguousWrite(err) {
		after, readErr := scoped.GetExperiment(ctx, id)
		if destroyed(state, after, readErr) {
			return
		}
		if readErr != nil {
			fate = fmt.Sprintf("Whether the experiment is deleted is not known, because reading it failed "+
				"too: %s.", readErr)
		}
	}
	resp.Diagnostics.AddError("Cannot delete the experiment",
		fmt.Sprintf("%s\n\n%s Its name is now %q: it was renamed first, to free the name it had.%s",
			explain(err, workspaceOfState), fate, name, restored))
}

// destroyed reports whether a read of the experiment says that there is
// nothing left for a destroy to do: the experiment is gone, its id belongs
// to an experiment that is not this resource's to touch, or it is deleted
// under the name the provider gives an experiment before deleting it.
func destroyed(state experimentModel, onServer client.Experiment, err error) bool {
	switch {
	case err != nil:
		return client.IsNotFound(err)
	case isAnotherExperiment(state, onServer):
		return true
	default:
		return onServer.LifecycleStage == client.StageDeleted && isTombstone(onServer.Name, onServer.ID)
	}
}

// holds says what stands in the way of destroying an experiment without
// force_destroy: "run", "trace", "logged model", or nothing. These are
// what the experiment was made to collect, and what `mlflow gc` removes
// for good once the experiment is deleted.
func (r *experimentResource) holds(
	ctx context.Context, scoped *client.Client, id string, diags *diag.Diagnostics,
) string {
	questions := []struct {
		kind string
		ask  func(ctx context.Context, experimentID string) (bool, error)
	}{
		{kind: "run", ask: scoped.ExperimentHasRuns},
		{kind: "trace", ask: scoped.ExperimentHasTraces},
		{kind: "logged model", ask: scoped.ExperimentHasLoggedModels},
	}
	for _, question := range questions {
		found, err := question.ask(ctx, id)
		if err != nil {
			diags.AddError(fmt.Sprintf("Cannot tell whether the experiment holds %ss", question.kind),
				explain(err, workspaceOfState))
			return ""
		}
		if found {
			return question.kind
		}
	}
	return ""
}

// ImportState takes the id of an experiment, or "<workspace>/<id>" on a
// server with workspaces. Neither part can hold a slash: the id is a
// number, and MLflow allows none in the name of a workspace.
func (r *experimentResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	workspace, id, hasWorkspace := strings.Cut(req.ID, "/")
	if !hasWorkspace {
		workspace, id = "", req.ID
	}
	if id == "" || (hasWorkspace && workspace == "") || strings.Contains(id, "/") {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected the id of the experiment, such as 12, or on a server with workspaces "+
				"<workspace>/<id>, such as team-a/12; got %q.", req.ID))
		return
	}
	if hasWorkspace {
		mlflow, info, diags := r.data.server(ctx, capability.Tracking)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		if !info.WorkspacesEnabled {
			resp.Diagnostics.AddError("The server runs without workspaces",
				fmt.Sprintf("The import ID %q names the workspace %q, and the MLflow server at %s runs without "+
					"workspaces. Import the experiment by its id alone: %s.", req.ID, workspace, mlflow.TrackingURI(), id))
			return
		}
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrWorkspace), workspace)...)
	}
	// The read that follows finds the experiment by this id, in that
	// workspace, and writes the id as the server spells it: it reads "041"
	// as 41.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrID), id)...)
	// The switch exists only in Terraform; an imported experiment gets its
	// default, so that a configuration without it plans nothing.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrForceDestroy), false)...)
}
