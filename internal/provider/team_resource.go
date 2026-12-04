package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.zitadel.com/zitadel/v5/api"
)

var (
	_ resource.ResourceWithConfigure   = (*teamResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*teamResource)(nil)
	_ resource.ResourceWithImportState = (*teamResource)(nil)
)

func newTeamResource() resource.Resource {
	return &teamResource{}
}

type teamResource struct {
	data *providerData
}

type teamResourceModel struct {
	ProjectID types.String `tfsdk:"project_id"`
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	CreatedAt types.String `tfsdk:"created_at"`
}

func (r *teamResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team"
}

func (r *teamResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A team: a group of users in a project, which can represent a customer.\n\n" +
			"Destroying a team deactivates it: it removes its memberships and deactivates the users whose " +
			"lifecycle the team owns. A deactivated team is kept, and its name stays taken.",
		Attributes: map[string]schema.Attribute{
			"project_id": projectIDAttribute(),
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of the team.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the team, unique within the project, ignoring case.",
				Required:            true,
				Validators:          []validator.String{noSurroundingSpace()},
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the team was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *teamResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configuredProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *teamResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	r.data.planDefaultProjectID(ctx, req, resp)
}

func (r *teamResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan teamResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	projectID := r.data.projectIDOrDefault(plan.ProjectID, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	team, err := successResponse[*api.TeamResponse](r.data.client.CreateTeam(ctx,
		&api.CreateTeamRequest{Name: plan.Name.ValueString()},
		api.CreateTeamParams{ProjectID: api.ProjectID(projectID)}))
	if err != nil {
		resp.Diagnostics.AddError("Cannot create the team", err.Error())
		return
	}
	plan.ProjectID = types.StringValue(projectID)
	plan.setFromAPI(team)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *teamResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state teamResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	team, err := successResponse[*api.TeamResponse](r.data.client.GetTeam(ctx,
		api.GetTeamParams{TeamID: api.TeamID(state.ID.ValueString())}))
	if err == nil && team.Status == api.TeamStatusDeactivated {
		resp.State.RemoveResource(ctx)
		return
	}
	if gone, err := r.data.objectGone(ctx, state.ProjectID.ValueString(), err); gone {
		resp.State.RemoveResource(ctx)
		return
	} else if err != nil {
		resp.Diagnostics.AddError("Cannot read the team", err.Error())
		return
	}
	state.setFromAPI(team)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *teamResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan teamResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	team, err := successResponse[*api.TeamResponse](r.data.client.UpdateTeam(ctx,
		&api.UpdateTeamRequest{Name: api.NewOptString(plan.Name.ValueString())},
		api.UpdateTeamParams{TeamID: api.TeamID(plan.ID.ValueString())}))
	if err != nil {
		resp.Diagnostics.AddError("Cannot rename the team", err.Error())
		return
	}
	plan.setFromAPI(team)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *teamResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state teamResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := successResponse[*api.DeactivateTeamNoContent](r.data.client.DeactivateTeam(ctx,
		api.DeactivateTeamParams{TeamID: api.TeamID(state.ID.ValueString())}))
	if gone, err := r.data.objectGone(ctx, state.ProjectID.ValueString(), err); !gone && err != nil {
		resp.Diagnostics.AddError("Cannot deactivate the team", err.Error())
	}
}

// ImportState takes `<project_id>:<team_id>`.
func (r *teamResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	projectID, teamID, err := splitImportID(req.ID, "team_id")
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), projectID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), teamID)...)
}

func (m *teamResourceModel) setFromAPI(team *api.TeamResponse) {
	m.ID = types.StringValue(team.ID)
	m.Name = types.StringValue(team.Name)
	m.CreatedAt = rfc3339Value(team.CreatedAt)
}
