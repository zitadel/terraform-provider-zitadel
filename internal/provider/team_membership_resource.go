package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.zitadel.com/zitadel/v5/api"
)

var (
	_ resource.ResourceWithConfigure   = (*teamMembershipResource)(nil)
	_ resource.ResourceWithImportState = (*teamMembershipResource)(nil)
)

func newTeamMembershipResource() resource.Resource {
	return &teamMembershipResource{}
}

type teamMembershipResource struct {
	data *providerData
}

type teamMembershipResourceModel struct {
	TeamID types.String `tfsdk:"team_id"`
	UserID types.String `tfsdk:"user_id"`
}

func (r *teamMembershipResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team_membership"
}

func (r *teamMembershipResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A user's active membership of a team in the same project. The user carries the roles " +
			"the team holds. Destroying the membership removes the user from the team and revokes their grants " +
			"that are limited to it.",
		Attributes: map[string]schema.Attribute{
			"team_id": schema.StringAttribute{
				MarkdownDescription: "The team.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"user_id": schema.StringAttribute{
				MarkdownDescription: "The user, of the team's project.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
		},
	}
}

func (r *teamMembershipResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configuredProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *teamMembershipResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan teamMembershipResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := successResponse[*api.TeamMembership](r.data.client.CreateTeamMembership(ctx,
		&api.CreateTeamMembershipRequest{UserID: api.UserID(plan.UserID.ValueString())},
		api.CreateTeamMembershipParams{TeamID: api.TeamID(plan.TeamID.ValueString())}))
	if err != nil {
		resp.Diagnostics.AddError("Cannot add the user to the team", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read asks for the user as a member of the team, which the API answers only
// while the user is an active member.
func (r *teamMembershipResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state teamMembershipResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := successResponse[*api.User](r.data.client.GetUser(ctx, api.GetUserParams{
		UserID: api.UserID(state.UserID.ValueString()),
		TeamID: api.NewOptTeamID(api.TeamID(state.TeamID.ValueString())),
	}))
	if err == nil {
		return
	}
	// The API also answers not found when the credential cannot see the
	// team: only forget the membership when the team can still be read.
	if isNotFound(err) {
		_, teamErr := successResponse[*api.TeamResponse](r.data.client.GetTeam(ctx, api.GetTeamParams{TeamID: api.TeamID(state.TeamID.ValueString())}))
		if teamErr == nil {
			resp.State.RemoveResource(ctx)
			return
		}
		err = fmt.Errorf("%w; the team %s cannot be read either (%v), so the credential may have lost access to "+
			"it, and the membership is kept in the state", err, state.TeamID.ValueString(), teamErr)
	}
	resp.Diagnostics.AddError("Cannot read the team membership", err.Error())
}

func (r *teamMembershipResource) Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse) {
	// Every attribute requires replacement.
}

func (r *teamMembershipResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state teamMembershipResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := successResponse[*api.DeleteTeamMembershipNoContent](r.data.client.DeleteTeamMembership(ctx,
		api.DeleteTeamMembershipParams{
			TeamID: api.TeamID(state.TeamID.ValueString()),
			UserID: api.UserID(state.UserID.ValueString()),
		}))
	if err != nil {
		// Removing a user who is no member answers 204: an error is the
		// team or the credential, not a membership that is gone.
		resp.Diagnostics.AddError("Cannot remove the user from the team", err.Error())
	}
}

// ImportState takes `<team_id>:<user_id>`.
func (r *teamMembershipResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	teamID, userID, ok := strings.Cut(req.ID, ":")
	if !ok || teamID == "" || userID == "" {
		resp.Diagnostics.AddError("Invalid import ID", "Expected <team_id>:<user_id>, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("team_id"), teamID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_id"), userID)...)
}
