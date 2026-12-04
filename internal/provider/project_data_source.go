package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.zitadel.com/zitadel/v5/api"
)

var _ datasource.DataSourceWithConfigure = (*projectDataSource)(nil)

func newProjectDataSource() datasource.DataSource {
	return &projectDataSource{}
}

type projectDataSource struct {
	data *providerData
}

type projectDataSourceModel struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Origins      types.List   `tfsdk:"origins"`
	OwningTeamID types.String `tfsdk:"owning_team_id"`
	CreatedAt    types.String `tfsdk:"created_at"`
}

var projectOriginType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"pattern": types.StringType,
	"kind":    types.StringType,
}}

func (d *projectDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project"
}

func (d *projectDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads a project.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of the project. Defaults to the provider's `project_id`.",
				Optional:            true,
				Computed:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the project.",
				Computed:            true,
			},
			"origins": schema.ListAttribute{
				MarkdownDescription: "The project's origin patterns, each with its `pattern` and `kind`.",
				Computed:            true,
				ElementType:         projectOriginType,
			},
			"owning_team_id": schema.StringAttribute{
				MarkdownDescription: "The team that owns the project, or null while nobody has claimed it.",
				Computed:            true,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the project was created.",
				Computed:            true,
			},
		},
	}
}

func (d *projectDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.data = configuredProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *projectDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config projectDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	projectID := d.data.projectIDOrDefault(config.ID, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	project, err := successResponse[*api.ProjectDetailResponse](d.data.client.GetProject(ctx,
		api.GetProjectParams{ProjectID: api.ProjectID(projectID)}))
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the project", err.Error())
		return
	}

	origins := make([]attr.Value, 0, len(project.Origins))
	for _, o := range project.Origins {
		origin, diags := types.ObjectValue(projectOriginType.AttrTypes, map[string]attr.Value{
			"pattern": types.StringValue(o.Pattern),
			"kind":    types.StringValue(string(o.Kind)),
		})
		resp.Diagnostics.Append(diags...)
		origins = append(origins, origin)
	}
	list, diags := types.ListValue(projectOriginType, origins)
	resp.Diagnostics.Append(diags...)

	state := projectDataSourceModel{
		ID:           types.StringValue(project.ID),
		Name:         types.StringValue(project.Name),
		Origins:      list,
		OwningTeamID: types.StringNull(),
		CreatedAt:    rfc3339Value(project.CreatedAt),
	}
	if team, ok := project.OwningTeamID.Get(); ok {
		state.OwningTeamID = types.StringValue(string(team))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
