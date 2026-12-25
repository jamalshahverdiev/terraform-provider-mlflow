package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*userDataSource)(nil)

type userDataSource struct {
	data *providerData
}

func newUserDataSource() datasource.DataSource {
	return &userDataSource{}
}

// userDataModel is what the data source says of a user: what the server
// says of one. Nothing of a password is among it.
type userDataModel struct {
	ID       types.Int64  `tfsdk:"id"`
	Username types.String `tfsdk:"username"`
	IsAdmin  types.Bool   `tfsdk:"is_admin"`
}

func (d *userDataSource) Metadata(
	_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_user"
}

func (d *userDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An existing user of MLflow's basic-auth app, looked up by its name. The server shows " +
			"every user to an administrator, and every other user itself alone: a provider whose user is no " +
			"administrator reads its own user with this data source and no other.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "Number the server gave the user. It is not what identifies the user: that is " +
					"`username`, which is what an `mlflow_role_assignment` and an `mlflow_user_permission` take. " +
					"The server names other objects after the number, such as the roles `__user_<id>__` in which it " +
					"keeps the permissions that the user holds directly, and it is the `user_id` of those two " +
					"resources.",
			},
			attrUsername: schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The name to look up, exactly as the user has it: the server compares a name " +
					"exactly, the case of the letters and white space included.",
				Validators: lookedUpUsername(),
			},
			attrIsAdmin: schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether the user is an administrator of the server, who may do everything there.",
			},
		},
	}
}

// lookedUpUsername accepts the name of a user that somebody created. It is
// not held to the length the resource holds a name to: the two older tested
// releases leave the length to their database, and SQLite stores a longer
// name, whose user is looked up like any other. What no lookup is sent for is
// an empty name, which no release stores, and one with a NUL character, which
// a server on PostgreSQL answers with a fault of its own.
func lookedUpUsername() []validator.String {
	return []validator.String{
		stringvalidator.UTF8LengthAtLeast(1),
		stringvalidator.RegexMatches(withoutNUL, "must not have a NUL character in it"),
	}
}

func (d *userDataSource) Configure(
	_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse,
) {
	d.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// Read asks for the basic-auth app and for no administrator, unlike the
// resource: the app lets every user read itself, so a configuration can
// look up the user the provider logs in as, whoever that is. The server
// says what it refuses.
func (d *userDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config userDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := d.data.server(ctx, capability.UserRead)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := config.Username.ValueString()
	user, err := mlflow.GetUser(ctx, name)
	switch {
	case client.IsNotFound(err):
		resp.Diagnostics.AddError("No such user", fmt.Sprintf("The MLflow server at %s has no user named %q. The "+
			"server compares a name exactly, the case of the letters and white space included.",
			mlflow.TrackingURI(), name))
		return
	case client.IsPermissionDenied(err):
		// The app answers in one sentence for a user that the provider's
		// user may not read and for a user that does not exist, so the
		// refusal says nothing of whether there is a user of the name.
		resp.Diagnostics.AddError("The user is not shown to the provider's user", fmt.Sprintf("%s\n\nThe server "+
			"refuses this to %s. MLflow's basic-auth app shows every user to an administrator and every other user "+
			"itself alone, and it refuses in the same words for a user that does not exist.",
			sentence(err.Error()), theProvidersUser(info)))
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the user", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, userDataModel{
		ID:       types.Int64Value(int64(user.ID)),
		Username: types.StringValue(user.Username),
		IsAdmin:  types.BoolValue(user.IsAdmin),
	})...)
}
