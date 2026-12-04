package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.zitadel.com/zitadel/v5/api"
)

var (
	_ resource.ResourceWithConfigure   = (*projectOriginResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*projectOriginResource)(nil)
	_ resource.ResourceWithImportState = (*projectOriginResource)(nil)
)

func newProjectOriginResource() resource.Resource {
	return &projectOriginResource{}
}

type projectOriginResource struct {
	data *providerData
}

type projectOriginResourceModel struct {
	ProjectID types.String `tfsdk:"project_id"`
	Pattern   types.String `tfsdk:"pattern"`
	Kind      types.String `tfsdk:"kind"`
}

func (r *projectOriginResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_origin"
}

func (r *projectOriginResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An origin pattern of a project: a web origin the project accepts requests from.\n\n" +
			"While a project has no patterns, it admits no origin except a loopback origin. Admitting an origin " +
			"is not serving it: a new `primary` origin serves nothing until the next `zitadel_deployment` to " +
			"primary. The plan after the origin is added deploys the `zitadel_deployment` again; to deploy in " +
			"the same apply, set the deployment's `replace_triggered_by` to the origin.",
		Attributes: map[string]schema.Attribute{
			"project_id": projectIDAttribute(),
			"pattern": schema.StringAttribute{
				MarkdownDescription: "The origin pattern: an exact origin, such as `https://app.example.com`, for " +
					"`primary`, or an origin with at most one `*`, such as `https://*.preview.example.com`, for `preview`.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{noSurroundingSpace()},
			},
			"kind": schema.StringAttribute{
				MarkdownDescription: "What the pattern is for: `primary` admits requests from the origins it matches, " +
					"`preview` bounds which URLs a preview deployment may target.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{oneOfEnum(api.ProjectOriginKind("").AllValues())},
			},
		},
	}
}

func (r *projectOriginResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configuredProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *projectOriginResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	r.data.planDefaultProjectID(ctx, req, resp)
}

func (r *projectOriginResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectOriginResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	projectID := r.data.projectIDOrDefault(plan.ProjectID, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	added, err := successResponse[*api.AddOriginResponse](r.data.client.AddProjectOrigin(ctx, &api.ProjectOrigin{
		Pattern: plan.Pattern.ValueString(),
		Kind:    api.ProjectOriginKind(plan.Kind.ValueString()),
	}, api.AddProjectOriginParams{ProjectID: api.ProjectID(projectID)}))
	if err != nil {
		resp.Diagnostics.AddError("Cannot add the origin", err.Error())
		return
	}
	plan.ProjectID = types.StringValue(projectID)
	plan.Pattern = types.StringValue(added.Pattern)
	plan.Kind = types.StringValue(string(added.Kind))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectOriginResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectOriginResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	project, err := successResponse[*api.ProjectDetailResponse](r.data.client.GetProject(ctx,
		api.GetProjectParams{ProjectID: api.ProjectID(state.ProjectID.ValueString())}))
	if err != nil {
		// A project cannot be deleted: not finding it means the credential
		// cannot see it, which is no reason to forget the origin.
		resp.Diagnostics.AddError("Cannot read the project's origins", err.Error())
		return
	}
	for _, origin := range project.Origins {
		if origin.Pattern == state.Pattern.ValueString() {
			state.Kind = types.StringValue(string(origin.Kind))
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *projectOriginResource) Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse) {
	// Every attribute requires replacement.
}

func (r *projectOriginResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectOriginResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := successResponse[*api.RemoveProjectOriginNoContent](r.data.client.RemoveProjectOrigin(ctx,
		&api.RemoveProjectOriginReq{Pattern: state.Pattern.ValueString()},
		api.RemoveProjectOriginParams{ProjectID: api.ProjectID(state.ProjectID.ValueString())}))
	if err != nil {
		resp.Diagnostics.AddError("Cannot remove the origin", err.Error())
	}
}

// ImportState takes `<project_id>:<pattern>`. A project ID holds no colon, so
// the first one separates the two.
func (r *projectOriginResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	projectID, pattern, err := splitImportID(req.ID, "pattern")
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &projectOriginResourceModel{
		ProjectID: types.StringValue(projectID),
		Pattern:   types.StringValue(pattern),
		Kind:      types.StringNull(),
	})...)
}
