package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

var _ datasource.DataSourceWithConfigure = (*serverDataSource)(nil)

type serverDataSource struct {
	data *providerData
}

func newServerDataSource() datasource.DataSource {
	return &serverDataSource{}
}

type serverModel struct {
	Version           types.String `tfsdk:"version"`
	StoreType         types.String `tfsdk:"store_type"`
	WorkspacesEnabled types.Bool   `tfsdk:"workspaces_enabled"`
	GatewayEnabled    types.Bool   `tfsdk:"gateway_enabled"`
	AuthEnabled       types.Bool   `tfsdk:"auth_enabled"`
	CurrentUser       types.String `tfsdk:"current_user"`
	IsAdmin           types.Bool   `tfsdk:"is_admin"`
}

func (d *serverDataSource) Metadata(
	_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_server"
}

func (d *serverDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "What the provider found out about the MLflow server it is configured for: the " +
			"release, the kind of store, which optional parts are switched on and who the provider is to the " +
			"server. Use it in conditions, and include its values in a bug report. It takes no arguments and " +
			"works on every supported server, for any user.",
		Attributes: map[string]schema.Attribute{
			"version": schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "MLflow release of the server, such as `3.18.1`; a development build reports " +
					"the release it leads to. Null when the server does not tell its version to the provider's user.",
			},
			"store_type": schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Kind of backend store: `SqlStore` for a database, `FileStore` for a " +
					"directory, on which a server starts only when a setting of its own allows it. Null when the " +
					"server reports neither. Registered models, webhooks and the AI Gateway need `SqlStore`.",
			},
			"workspaces_enabled": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether the server runs with workspaces (`--enable-workspaces`).",
			},
			"gateway_enabled": schema.BoolAttribute{
				Computed: true,
				MarkdownDescription: "Whether the server serves the AI Gateway. Releases without a switch for it " +
					"serve it whenever the backend store is a database.",
			},
			"auth_enabled": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether the server runs MLflow's basic-auth app (`--app-name basic-auth`).",
			},
			"current_user": schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "User the provider is authenticated as. Null without the basic-auth app, and " +
					"when the app does not say.",
			},
			"is_admin": schema.BoolAttribute{
				Computed: true,
				MarkdownDescription: "Whether `current_user` is an administrator of the basic-auth app. `false` " +
					"without the app, where nobody is restricted.",
			},
		},
	}
}

func (d *serverDataSource) Configure(
	_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse,
) {
	d.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *serverDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	mlflow, diags := d.data.mlflow()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	info, err := mlflow.Server(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot identify the MLflow server", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, serverModelOf(info))...)
}

func serverModelOf(info capability.ServerInfo) serverModel {
	return serverModel{
		Version:           textOrNull(info.Version.String()),
		StoreType:         textOrNull(info.StoreType),
		WorkspacesEnabled: types.BoolValue(info.WorkspacesEnabled),
		GatewayEnabled:    types.BoolValue(info.GatewayEnabled),
		AuthEnabled:       types.BoolValue(info.AuthEnabled),
		CurrentUser:       textOrNull(info.CurrentUser),
		IsAdmin:           types.BoolValue(info.IsAdmin),
	}
}

// textOrNull maps the empty string, which the client uses for "the server
// did not say", to null.
func textOrNull(text string) types.String {
	if text == "" {
		return types.StringNull()
	}
	return types.StringValue(text)
}
