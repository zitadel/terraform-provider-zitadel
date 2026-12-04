package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.zitadel.com/zitadel/v5/api"
)

var (
	_ datasource.DataSourceWithConfigure        = (*teamDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*teamDataSource)(nil)
)

func newTeamDataSource() datasource.DataSource {
	return &teamDataSource{}
}

type teamDataSource struct {
	data *providerData
}

type teamDataSourceModel struct {
	ProjectID types.String `tfsdk:"project_id"`
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	Status    types.String `tfsdk:"status"`
	CreatedAt types.String `tfsdk:"created_at"`
}

func (d *teamDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team"
}

func (d *teamDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads a team of a project, by its ID or by its name.",
		Attributes: map[string]schema.Attribute{
			"project_id": schema.StringAttribute{
				MarkdownDescription: "The project of the team. Defaults to the provider's `project_id`.",
				Optional:            true,
				Computed:            true,
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of the team. Exactly one of `id` and `name` is set.",
				Optional:            true,
				Computed:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the team, matched ignoring case. Exactly one of `id` and `name` is set.",
				Optional:            true,
				Computed:            true,
			},
			"status": schema.StringAttribute{
				MarkdownDescription: "`active`, or `deactivated` once the team was deleted.",
				Computed:            true,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the team was created.",
				Computed:            true,
			},
		},
	}
}

func (d *teamDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *teamDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.data = configuredProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *teamDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config teamDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	projectID := d.data.projectIDOrDefault(config.ProjectID, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	var team *api.TeamResponse
	var err error
	if !config.ID.IsNull() {
		team, err = successResponse[*api.TeamResponse](d.data.client.GetTeam(ctx, api.GetTeamParams{TeamID: api.TeamID(config.ID.ValueString())}))
	} else {
		var page *api.QueryTeamsResponse
		page, err = successResponse[*api.QueryTeamsResponse](d.data.client.QueryTeams(ctx, &api.QueryTeamsRequest{
			Filter: []api.QueryTeamsRequestFilterItem{{
				Field:     api.TeamFilterFieldName,
				Operation: api.FilterOperationEquals,
				Value:     api.NewOptFilterValue(api.NewStringFilterValue(config.Name.ValueString())),
			}},
		}, api.QueryTeamsParams{ProjectID: api.NewOptProjectID(api.ProjectID(projectID))}))
		if err == nil && len(page.Teams) == 0 {
			err = fmt.Errorf("project %s has no team named %q", projectID, config.Name.ValueString())
		}
		if err == nil {
			team = &page.Teams[0]
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the team", err.Error())
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &teamDataSourceModel{
		ProjectID: types.StringValue(projectID),
		ID:        types.StringValue(team.ID),
		Name:      types.StringValue(team.Name),
		Status:    types.StringValue(string(team.Status)),
		CreatedAt: rfc3339Value(team.CreatedAt),
	})...)
}
