package provider

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.zitadel.com/zitadel/v5/api"
	"go.zitadel.com/zitadel/v5/ogenx"
)

var (
	_ resource.ResourceWithConfigure   = (*deploymentResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*deploymentResource)(nil)
	_ resource.ResourceWithImportState = (*deploymentResource)(nil)
)

func newDeploymentResource() resource.Resource {
	return &deploymentResource{}
}

type deploymentResource struct {
	data *providerData
}

type deploymentResourceModel struct {
	ProjectID   types.String `tfsdk:"project_id"`
	ReleaseID   types.String `tfsdk:"release_id"`
	PreviewURLs types.List   `tfsdk:"preview_urls"`
	TTL         types.String `tfsdk:"ttl"`
	Message     types.String `tfsdk:"message"`

	ID         types.String `tfsdk:"id"`
	Kind       types.String `tfsdk:"kind"`
	Status     types.String `tfsdk:"status"`
	Targets    types.List   `tfsdk:"targets"`
	DeployedAt types.String `tfsdk:"deployed_at"`
}

func (r *deploymentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_deployment"
}

func (r *deploymentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A deployment: it makes a `zitadel_release` live on the project's primary origins, " +
			"or on preview URLs, and freezes the project's variable values for its kind.\n\n" +
			"The newest deployment to primary serves the primary origins it names and every request with no " +
			"`Origin`. Terraform deploys the release again when the deployment no longer serves what it " +
			"describes: when a later deployment replaced it, for example one made with `zitadel deploy` or " +
			"another `zitadel_deployment` to primary, when the project has a primary origin the deployment does " +
			"not name, or when another deployment took over one of its preview URLs. Keep one " +
			"`zitadel_deployment` to primary per project.\n\n" +
			"Every change deploys again and records a new deployment with a new `id`. A primary deployment " +
			"needs at least one primary `zitadel_project_origin`. A primary origin added later serves nothing " +
			"until the next deployment. The plan after the origin is added deploys again, or set " +
			"`replace_triggered_by` to the origin to deploy in the same apply; `depends_on` only orders the " +
			"two.\n\n" +
			"A preview that expired, after its `ttl`, is not deployed again: change the deployment, or replace " +
			"it, to bring the preview back.\n\n" +
			"Destroying a preview deployment ends the previews it still serves. A primary deployment cannot be " +
			"undone: destroying it leaves its release live and only removes it from the Terraform state.",
		Attributes: map[string]schema.Attribute{
			"project_id": projectIDAttribute(),
			"release_id": schema.StringAttribute{
				MarkdownDescription: "The release to make live: the `id` of a `zitadel_release`.",
				Required:            true,
			},
			"preview_urls": schema.ListAttribute{
				MarkdownDescription: "The preview URLs to deploy to, each matching a `preview` origin pattern of the " +
					"project. Leave it out to deploy to the project's primary origins.",
				Optional:      true,
				ElementType:   types.StringType,
				Validators:    []validator.List{listvalidator.SizeAtLeast(1)},
				PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplace()},
			},
			"ttl": schema.StringAttribute{
				MarkdownDescription: "How long a preview stays live after it is deployed, as an ISO-8601 duration " +
					"such as `P7D`. Only for `preview_urls`.",
				Optional: true,
				Validators: []validator.String{
					stringvalidator.AlsoRequires(path.MatchRoot("preview_urls")),
				},
			},
			"message": schema.StringAttribute{
				MarkdownDescription: "A short summary of why the release is deployed.",
				Optional:            true,
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of the newest deployment this resource made.",
				Computed:            true,
			},
			"kind": schema.StringAttribute{
				MarkdownDescription: "`primary` for the project's primary origins, `preview` for preview URLs.",
				Computed:            true,
			},
			"status": schema.StringAttribute{
				MarkdownDescription: "`live` while the deployment serves its release, `inactive` once a later " +
					"deployment replaced it or its previews expired or were removed.",
				Computed: true,
			},
			"targets": schema.ListAttribute{
				MarkdownDescription: "The origins the release went live on.",
				Computed:            true,
				ElementType:         types.StringType,
			},
			"deployed_at": schema.StringAttribute{
				MarkdownDescription: "When the release went live.",
				Computed:            true,
			},
		},
	}
}

func (r *deploymentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configuredProviderData(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan deploys again when the deployment no longer serves what it
// describes. A primary deployment does not when a later one replaced it, or
// when the project has a primary origin it does not name. A preview
// deployment does not when another deployment serves one of its URLs; one
// that expired or was removed is left so, or it would never expire.
//
// Deploying again undoes the deployment that replaced this one, which may be
// a rollback made in the console or with the CLI during an incident, so the
// plan warns and names it.
func (r *deploymentResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	r.data.planDefaultProjectID(ctx, req, resp)
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || resp.Diagnostics.HasError() {
		return
	}
	var state deploymentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID := state.ProjectID.ValueString()
	var targets []string
	resp.Diagnostics.Append(state.Targets.ElementsAs(ctx, &targets, false)...)
	if resp.Diagnostics.HasError() {
		return
	}

	replaced := false
	// The deployments that serve, now, what this one served.
	var replacements []*api.Deployment
	primary := state.Kind.ValueString() == string(api.DeploymentKindPrimary)
	if primary {
		project, err := successResponse[*api.ProjectDetailResponse](r.data.client.GetProject(ctx,
			api.GetProjectParams{ProjectID: api.ProjectID(projectID)}))
		if err != nil {
			resp.Diagnostics.AddError("Cannot read the project's origins", err.Error())
			return
		}
		for _, origin := range project.Origins {
			if origin.Kind == api.ProjectOriginKindPrimary && !slices.Contains(targets, origin.Pattern) {
				replaced = true
			}
		}
	}
	if !primary || state.Status.ValueString() != string(api.DeploymentStatusLive) {
		for _, target := range targets {
			serving, err := r.servingDeployment(ctx, projectID, target)
			if err != nil {
				resp.Diagnostics.AddError("Cannot read what "+target+" serves", err.Error())
				return
			}
			if serving == nil || string(serving.ID) == state.ID.ValueString() {
				continue
			}
			replaced = true
			if !slices.ContainsFunc(replacements, func(d *api.Deployment) bool { return d.ID == serving.ID }) {
				replacements = append(replacements, serving)
			}
		}
		// A primary deployment that is no longer live was replaced, even when
		// what replaced it serves none of its origins any more.
		if primary {
			replaced = true
		}
	}
	var planned types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("release_id"), &planned)...)
	deploying := "the release this resource names"
	if !planned.IsUnknown() {
		deploying = "release " + planned.ValueString()
	}
	for _, d := range replacements {
		if !planned.IsUnknown() && planned.ValueString() == string(d.ReleaseID) {
			continue
		}
		how := "deployed"
		if d.Metadata.Reason == api.DeploymentReasonRollback {
			how = "a rollback"
		}
		if by, ok := d.Metadata.DeployedBy.Get(); ok {
			how += " by " + by
		}
		resp.Diagnostics.AddAttributeWarning(path.Root("release_id"), "This plan undoes deployment "+string(d.ID),
			fmt.Sprintf("Deployment %s of release %s, %s at %s, replaced deployment %s. Applying this plan "+
				"deploys %s over it.\n\n"+
				"If that deployment is meant to stay, such as a rollback during an incident, do not apply this "+
				"plan: set release_id to %s first, or remove this resource from the configuration.",
				d.ID, d.ReleaseID, how, d.DeployedAt.Format(time.RFC3339), state.ID.ValueString(), deploying,
				d.ReleaseID))
	}
	if !replaced {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("status"), types.StringValue(string(api.DeploymentStatusLive)))...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("id"), types.StringUnknown())...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("kind"), types.StringUnknown())...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("targets"), types.ListUnknown(types.StringType))...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("deployed_at"), types.StringUnknown())...)
}

func (r *deploymentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan deploymentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	projectID := r.data.projectIDOrDefault(plan.ProjectID, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ProjectID = types.StringValue(projectID)
	r.deploy(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *deploymentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan deploymentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.deploy(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// deploy creates the deployment m describes and sets its computed attributes.
func (r *deploymentResource) deploy(ctx context.Context, m *deploymentResourceModel, diags *diag.Diagnostics) {
	request := &api.CreateDeploymentRequest{
		ReleaseID: api.NewOptReleaseID(api.ReleaseID(m.ReleaseID.ValueString())),
		Targets:   api.NewDeploymentPrimaryTargetDeploymentTargetsRequest(api.DeploymentPrimaryTargetPrimary),
		Reason:    api.NewOptDeploymentReason(api.DeploymentReasonDeploy),
	}
	if !m.PreviewURLs.IsNull() {
		var urls []string
		diags.Append(m.PreviewURLs.ElementsAs(ctx, &urls, false)...)
		request.Targets = api.NewDeploymentPreviewUrlsDeploymentTargetsRequest(urls)
	}
	if !m.TTL.IsNull() {
		ttl, err := ogenx.ParseISODuration(m.TTL.ValueString())
		if err != nil {
			diags.AddAttributeError(path.Root("ttl"), "Invalid ttl", err.Error())
		}
		request.TTL = api.NewOptPreviewTTL(api.PreviewTTL(ttl))
	}
	if !m.Message.IsNull() {
		request.Message = api.NewOptString(m.Message.ValueString())
	}
	if diags.HasError() {
		return
	}

	res, err := r.data.client.CreateDeployment(ctx, request, api.CreateDeploymentParams{ProjectID: api.ProjectID(m.ProjectID.ValueString())})
	if err != nil {
		diags.AddError("Cannot deploy the release", err.Error())
		return
	}
	var deployment api.Deployment
	switch created := res.(type) {
	case *api.CreateDeploymentCreated:
		deployment = api.Deployment(*created)
	case *api.CreateDeploymentOK:
		deployment = api.Deployment(*created)
	default:
		diags.AddError("Cannot deploy the release", responseError(res).Error())
		return
	}
	diags.Append(m.setFromAPI(&deployment)...)
}

func (r *deploymentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state deploymentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	deployment, err := successResponse[*api.Deployment](r.data.client.GetDeployment(ctx, api.GetDeploymentParams{
		ProjectID:    api.ProjectID(state.ProjectID.ValueString()),
		DeploymentID: api.DeploymentID(state.ID.ValueString()),
	}))
	if gone, err := r.data.objectGone(ctx, state.ProjectID.ValueString(), err); gone {
		resp.State.RemoveResource(ctx)
		return
	} else if err != nil {
		resp.Diagnostics.AddError("Cannot read the deployment", err.Error())
		return
	}
	resp.Diagnostics.Append(state.setFromAPI(deployment)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *deploymentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state deploymentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || state.Kind.ValueString() != string(api.DeploymentKindPreview) {
		return
	}

	// The API ends a preview by its URL, whichever deployment serves it, so
	// only the URLs this deployment still serves are ended: another, such as
	// the replacement of this one, may have taken over the others.
	var urls []string
	resp.Diagnostics.Append(state.Targets.ElementsAs(ctx, &urls, false)...)
	for _, url := range urls {
		serving, err := r.servingDeployment(ctx, state.ProjectID.ValueString(), url)
		if err != nil {
			resp.Diagnostics.AddError("Cannot read what "+url+" serves", err.Error())
			continue
		}
		if serving == nil || string(serving.ID) != state.ID.ValueString() {
			continue
		}
		_, err = successResponse[*api.RemoveProjectPreviewNoContent](r.data.client.RemoveProjectPreview(ctx,
			&api.RemovePreviewRequest{Origin: api.Origin(url)},
			api.RemoveProjectPreviewParams{ProjectID: api.ProjectID(state.ProjectID.ValueString())}))
		if err != nil {
			resp.Diagnostics.AddError("Cannot end the preview of "+url, err.Error())
		}
	}
}

// servingDeployment returns the deployment the origin serves now, or nil
// when it serves none, as a preview URL whose preview expired.
func (r *deploymentResource) servingDeployment(ctx context.Context, projectID, origin string) (*api.Deployment, error) {
	live, err := successResponse[*api.ListDeploymentsResponse](r.data.client.ListDeployments(ctx, api.ListDeploymentsParams{
		ProjectID: api.ProjectID(projectID),
		Origin:    api.NewOptOrigin(api.Origin(origin)),
		Live:      api.NewOptBool(true),
	}))
	if err != nil || len(live.Deployments) == 0 {
		return nil, err
	}
	return &live.Deployments[0], nil
}

// ImportState takes `<project_id>:<deployment_id>`.
func (r *deploymentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	projectID, deploymentID, err := splitImportID(req.ID, "deployment_id")
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), projectID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), deploymentID)...)
}

func (m *deploymentResourceModel) setFromAPI(d *api.Deployment) diag.Diagnostics {
	m.ID = types.StringValue(string(d.ID))
	m.ReleaseID = types.StringValue(string(d.ReleaseID))
	m.Kind = types.StringValue(string(d.Kind))
	m.Status = types.StringValue(string(d.Status))
	m.DeployedAt = rfc3339Value(d.DeployedAt)
	targets := make([]attr.Value, 0, len(d.Targets))
	for _, t := range d.Targets {
		targets = append(targets, types.StringValue(string(t.Origin)))
	}
	var diags diag.Diagnostics
	m.Targets, diags = types.ListValue(types.StringType, targets)
	if d.Kind == api.DeploymentKindPreview && m.PreviewURLs.IsNull() {
		// An imported preview deployment: its targets are its preview URLs.
		m.PreviewURLs = m.Targets
	}
	return diags
}
