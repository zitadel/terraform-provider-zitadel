package provider

import (
	"context"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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
	_ resource.ResourceWithConfigure   = (*grantResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*grantResource)(nil)
	_ resource.ResourceWithImportState = (*grantResource)(nil)
)

func newGrantResource() resource.Resource {
	return &grantResource{}
}

type grantResource struct {
	data *providerData
}

type grantResourceModel struct {
	ProjectID types.String `tfsdk:"project_id"`
	ID        types.String `tfsdk:"id"`
	Relation  types.String `tfsdk:"relation"`
	UserID    types.String `tfsdk:"user_id"`
	TeamID    types.String `tfsdk:"team_id"`
	ExpiresAt types.String `tfsdk:"expires_at"`
	CreatedAt types.String `tfsdk:"created_at"`
}

func (r *grantResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_grant"
}

func (r *grantResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	requiresReplace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A grant: it gives a user or a team the `viewer`, `editor` or `admin` role on a " +
			"project. A grant cannot be changed: every change replaces it.",
		Attributes: map[string]schema.Attribute{
			"project_id": projectIDAttribute(),
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of the grant.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"relation": schema.StringAttribute{
				MarkdownDescription: "The role on the project: `viewer`, `editor` or `admin`.",
				Required:            true,
				PlanModifiers:       requiresReplace,
				Validators:          []validator.String{oneOfEnum(api.CreateGrantRequestRelation("").AllValues())},
			},
			"user_id": schema.StringAttribute{
				MarkdownDescription: "The user who holds the role. Exactly one of `user_id` and `team_id` is set.",
				Optional:            true,
				PlanModifiers:       requiresReplace,
				Validators: []validator.String{
					stringvalidator.ExactlyOneOf(path.MatchRoot("user_id"), path.MatchRoot("team_id")),
				},
			},
			"team_id": schema.StringAttribute{
				MarkdownDescription: "The team that holds the role. Exactly one of `user_id` and `team_id` is set.",
				Optional:            true,
				PlanModifiers:       requiresReplace,
			},
			"expires_at": schema.StringAttribute{
				MarkdownDescription: "When the grant stops authorizing, as an RFC 3339 time in the future. An " +
					"expired grant stays until it is destroyed.",
				Optional:      true,
				PlanModifiers: requiresReplace,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the grant was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *grantResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configuredProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *grantResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	r.data.planDefaultProjectID(ctx, req, resp)
}

func (r *grantResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan grantResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	projectID := r.data.projectIDOrDefault(plan.ProjectID, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	request := &api.CreateGrantRequest{Relation: api.CreateGrantRequestRelation(plan.Relation.ValueString())}
	if !plan.UserID.IsNull() {
		request.User = api.NewOptUserLocator(api.UserLocator{UserID: api.NewOptUserID(api.UserID(plan.UserID.ValueString()))})
	}
	if !plan.TeamID.IsNull() {
		request.Team = api.NewOptTeamLocator(api.TeamLocator{TeamID: api.NewOptTeamID(api.TeamID(plan.TeamID.ValueString()))})
	}
	if !plan.ExpiresAt.IsNull() {
		expiresAt, err := time.Parse(time.RFC3339, plan.ExpiresAt.ValueString())
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("expires_at"), "Invalid expires_at", err.Error())
			return
		}
		request.ExpiresAt = api.NewOptDateTime(expiresAt)
	}

	grant, err := successResponse[*api.Grant](r.data.client.CreateGrant(ctx, request,
		api.CreateGrantParams{ProjectID: api.ProjectID(projectID)}))
	if err != nil {
		resp.Diagnostics.AddError("Cannot create the grant", err.Error())
		return
	}
	plan.ProjectID = types.StringValue(projectID)
	plan.ID = types.StringValue(grant.ID)
	plan.CreatedAt = rfc3339Value(grant.CreatedAt)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *grantResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state grantResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	grant, err := successResponse[*api.Grant](r.data.client.GetGrant(ctx, api.GetGrantParams{
		ProjectID: api.ProjectID(state.ProjectID.ValueString()),
		GrantID:   state.ID.ValueString(),
	}))
	if gone, err := r.data.objectGone(ctx, state.ProjectID.ValueString(), err); gone {
		resp.State.RemoveResource(ctx)
		return
	} else if err != nil {
		resp.Diagnostics.AddError("Cannot read the grant", err.Error())
		return
	}
	state.Relation = types.StringValue(string(grant.Relation))
	state.CreatedAt = rfc3339Value(grant.CreatedAt)
	state.UserID = types.StringNull()
	if user, ok := grant.User.Get(); ok {
		state.UserID = types.StringValue(string(user.UserID))
	}
	state.TeamID = types.StringNull()
	if team, ok := grant.Team.Get(); ok {
		state.TeamID = types.StringValue(team.TeamID)
	}
	if expiresAt, ok := grant.ExpiresAt.Get(); ok {
		// Keep the configuration's spelling of the same time.
		configured, err := time.Parse(time.RFC3339, state.ExpiresAt.ValueString())
		if err != nil || !configured.Equal(expiresAt) {
			state.ExpiresAt = rfc3339Value(expiresAt)
		}
	} else {
		state.ExpiresAt = types.StringNull()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *grantResource) Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse) {
	// Every attribute requires replacement.
}

func (r *grantResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state grantResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := successResponse[*api.DeleteGrantNoContent](r.data.client.DeleteGrant(ctx, api.DeleteGrantParams{
		ProjectID: api.ProjectID(state.ProjectID.ValueString()),
		GrantID:   state.ID.ValueString(),
	}))
	if gone, err := r.data.objectGone(ctx, state.ProjectID.ValueString(), err); !gone && err != nil {
		resp.Diagnostics.AddError("Cannot delete the grant", err.Error())
	}
}

// ImportState takes `<project_id>:<grant_id>`.
func (r *grantResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	projectID, grantID, err := splitImportID(req.ID, "grant_id")
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), projectID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), grantID)...)
}
