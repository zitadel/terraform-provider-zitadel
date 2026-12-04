package provider

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.zitadel.com/zitadel/v5/api"
)

var (
	_ resource.ResourceWithConfigure   = (*releaseResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*releaseResource)(nil)
	_ resource.ResourceWithImportState = (*releaseResource)(nil)
)

func newReleaseResource() resource.Resource {
	return &releaseResource{}
}

type releaseResource struct {
	data *providerData
}

type releaseResourceModel struct {
	ProjectID       types.String         `tfsdk:"project_id"`
	Schemas         types.List           `tfsdk:"schemas"`
	FlowDefinitions types.List           `tfsdk:"flow_definitions"`
	IDPs            types.List           `tfsdk:"idps"`
	Applications    types.List           `tfsdk:"applications"`
	Policies        types.List           `tfsdk:"policies"`
	Branding        jsontypes.Normalized `tfsdk:"branding"`
	OAuth           jsontypes.Normalized `tfsdk:"oauth"`
	Message         types.String         `tfsdk:"message"`
	GitSHA          types.String         `tfsdk:"git_sha"`
	GitDirty        types.Bool           `tfsdk:"git_dirty"`

	ID          types.String `tfsdk:"id"`
	ContentHash types.String `tfsdk:"content_hash"`
	CreatedAt   types.String `tfsdk:"created_at"`
	Revoked     types.Bool   `tfsdk:"revoked"`
	Pointers    types.List   `tfsdk:"pointers"`
	RevisionIDs types.Map    `tfsdk:"revision_ids"`
}

var releasePointerType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"kind":        types.StringType,
	"handle":      types.StringType,
	"revision_id": types.StringType,
}}

func (r *releaseResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_release"
}

func (r *releaseResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	documents := func(description string) schema.ListAttribute {
		return schema.ListAttribute{
			MarkdownDescription: description + " Each is a JSON document, as `file()` reads it from `.zitadel/` or " +
				"`jsonencode()` writes it.",
			Optional:    true,
			ElementType: jsontypes.NormalizedType{},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A release: an immutable snapshot of a project's configuration, built from the same " +
			"documents the `zitadel` CLI deploys from `.zitadel/`. A release changes nothing by itself: a " +
			"`zitadel_deployment` makes it live.\n\n" +
			"The release is built in one transaction. Each document is compared with the project's newest " +
			"revision of the same handle: unchanged content reuses that revision, changed content allocates a " +
			"new one. A release with the same content as one the project already holds is that release, so " +
			"changing only `message`, `git_sha` or `git_dirty` builds no new release.\n\n" +
			"Documents reference each other by handle: a flow's `user_schema` names a schema by its `objectType`, " +
			"and a flow step's `sso_providers` names IdPs by `slug`. A handle the release does not carry resolves " +
			"to the project's newest revision of it. A document references a `zitadel_variable` as " +
			"`${{ NAME }}`; inside a Terraform string, write it as `$${{ NAME }}`.\n\n" +
			"Changing any document builds a new release, which gets a new `id`. Releases are kept as the project's " +
			"history: destroying this resource only removes it from the Terraform state.",
		Attributes: map[string]schema.Attribute{
			"project_id": projectIDAttribute(),
			"schemas": documents("The user schemas, as `POST /schemas` takes them. A schema in a release must " +
				"not declare `$id`."),
			"flow_definitions": documents("The flow definitions, as `POST /flow_definitions` takes them."),
			"idps": documents("The IdP connections, as `POST /idps` takes them. A client secret is a " +
				"`${{ NAME }}` reference to a secret `zitadel_variable`, never the secret itself."),
			"applications": documents("The applications, as `POST /applications` takes them. A client secret is " +
				"a `${{ NAME }}` reference to a secret `zitadel_variable`."),
			"policies": documents("The operation policies, as `POST /policies` takes them, one per `operation`."),
			"branding": schema.StringAttribute{
				MarkdownDescription: "The branding of the login, as a JSON document.",
				Optional:            true,
				CustomType:          jsontypes.NormalizedType{},
			},
			"oauth": schema.StringAttribute{
				MarkdownDescription: "The OAuth settings of the project, as a JSON document such as " +
					"`jsonencode({ enabled = true })`. Leave it out and the project's OAuth authorization server " +
					"does not answer while this release is deployed.",
				Optional:   true,
				CustomType: jsontypes.NormalizedType{},
			},
			"message": schema.StringAttribute{
				MarkdownDescription: "A short summary of what the release changes, like a git commit message.",
				Optional:            true,
			},
			"git_sha": schema.StringAttribute{
				MarkdownDescription: "The source commit the configuration was built from.",
				Optional:            true,
			},
			"git_dirty": schema.BoolAttribute{
				MarkdownDescription: "Whether the working tree had uncommitted changes, so the release does not " +
					"correspond exactly to `git_sha`.",
				Optional: true,
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of the release.",
				Computed:            true,
			},
			"content_hash": schema.StringAttribute{
				MarkdownDescription: "The content digest of the release: `sha256:` followed by 64 hex characters. " +
					"Two projects whose releases have the same digest run the same configuration.",
				Computed: true,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the release was built.",
				Computed:            true,
			},
			"revoked": schema.BoolAttribute{
				MarkdownDescription: "Whether the release was revoked. A revoked release cannot be deployed.",
				Computed:            true,
			},
			"pointers": schema.ListAttribute{
				MarkdownDescription: "The revisions the release pins, one per `kind` and `handle`, including the " +
					"ones it resolved from the project.",
				Computed:    true,
				ElementType: releasePointerType,
			},
			"revision_ids": schema.MapAttribute{
				MarkdownDescription: "The pinned revision IDs, keyed by `<kind>/<handle>`, such as " +
					"`schema/human-user`. A `zitadel_user`'s `schema` takes the revision ID of its schema.",
				Computed:    true,
				ElementType: types.StringType,
			},
		},
	}
}

func (r *releaseResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configuredProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *releaseResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	r.data.planDefaultProjectID(ctx, req, resp)
}

func (r *releaseResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan releaseResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	projectID := r.data.projectIDOrDefault(plan.ProjectID, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ProjectID = types.StringValue(projectID)
	r.build(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Update builds a new release: a release is immutable, and a changed
// document is another release.
func (r *releaseResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan releaseResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.build(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// build builds the release m describes and sets its computed attributes.
func (r *releaseResource) build(ctx context.Context, m *releaseResourceModel, diags *diag.Diagnostics) {
	request, err := m.buildRequest()
	if err != nil {
		diags.AddError("Invalid release document", err.Error())
		return
	}
	res, err := r.data.client.BuildRelease(ctx, request, api.BuildReleaseParams{ProjectID: api.ProjectID(m.ProjectID.ValueString())})
	if err != nil {
		diags.AddError("Cannot build the release", err.Error())
		return
	}
	var release api.Release
	switch built := res.(type) {
	case *api.BuildReleaseCreated:
		release = api.Release(*built)
	case *api.BuildReleaseOK:
		release = api.Release(*built)
	default:
		diags.AddError("Cannot build the release", responseError(res).Error())
		return
	}
	diags.Append(m.setFromAPI(&release)...)
}

// buildRequest is the buildRelease request for the documents in m. The
// documents are put together as the JSON body the API takes and decoded into
// the client's request type, which checks their shape.
func (m *releaseResourceModel) buildRequest() (*api.BuildReleaseRequest, error) {
	bundle := map[string]any{}
	// Each list's attribute is named after its key in the bundle.
	lists := []struct {
		kind string
		list types.List
	}{
		{"schemas", m.Schemas},
		{"flow_definitions", m.FlowDefinitions},
		{"idps", m.IDPs},
		{"applications", m.Applications},
		{"policies", m.Policies},
	}
	for _, l := range lists {
		kind, list := l.kind, l.list
		if list.IsNull() {
			continue
		}
		documents := make([]json.RawMessage, 0, len(list.Elements()))
		for i, element := range list.Elements() {
			document, ok := element.(jsontypes.Normalized)
			if !ok || document.IsNull() {
				return nil, fmt.Errorf("%s[%d] is not a JSON document", kind, i)
			}
			documents = append(documents, json.RawMessage(document.ValueString()))
		}
		bundle[kind] = documents
	}
	if !m.Branding.IsNull() {
		bundle["branding"] = json.RawMessage(m.Branding.ValueString())
	}
	if !m.OAuth.IsNull() {
		bundle["oauth"] = json.RawMessage(m.OAuth.ValueString())
	}

	body := map[string]any{"bundle": bundle}
	if !m.Message.IsNull() {
		body["message"] = m.Message.ValueString()
	}
	if !m.GitSHA.IsNull() {
		body["git_sha"] = m.GitSHA.ValueString()
	}
	if !m.GitDirty.IsNull() {
		body["git_dirty"] = m.GitDirty.ValueBool()
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	request := &api.BuildReleaseRequest{}
	if err := request.UnmarshalJSON(raw); err != nil {
		return nil, err
	}
	return request, nil
}

func (r *releaseResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state releaseResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	release, err := successResponse[*api.Release](r.data.client.GetRelease(ctx, api.GetReleaseParams{
		ProjectID: api.ProjectID(state.ProjectID.ValueString()),
		ReleaseID: api.ReleaseID(state.ID.ValueString()),
	}))
	if gone, err := r.data.objectGone(ctx, state.ProjectID.ValueString(), err); gone {
		resp.State.RemoveResource(ctx)
		return
	} else if err != nil {
		resp.Diagnostics.AddError("Cannot read the release", err.Error())
		return
	}
	resp.Diagnostics.Append(state.setFromAPI(release)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *releaseResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
	// A release is a record of the project's history, which a rollback can go
	// back to: it is kept.
}

// ImportState takes `<project_id>:<release_id>`. An imported release has no
// documents in state, so the next apply builds a release from the
// configuration's documents; when their content is the imported release's,
// that is the imported release again.
func (r *releaseResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	projectID, releaseID, err := splitImportID(req.ID, "release_id")
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), projectID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), releaseID)...)
}

// setFromAPI sets the attributes the API computes for a release.
func (m *releaseResourceModel) setFromAPI(release *api.Release) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(string(release.ID))
	m.ContentHash = types.StringValue(string(release.ContentHash))
	m.CreatedAt = rfc3339Value(release.Metadata.CreatedAt)
	m.Revoked = types.BoolValue(!release.RevokedAt.IsNull())

	pointers := make([]attr.Value, 0, len(release.Pointers))
	revisionIDs := make(map[string]attr.Value, len(release.Pointers))
	for _, p := range release.Pointers {
		pointer, d := types.ObjectValue(releasePointerType.AttrTypes, map[string]attr.Value{
			"kind":        types.StringValue(string(p.Kind)),
			"handle":      types.StringValue(p.Handle),
			"revision_id": types.StringValue(p.RevisionID),
		})
		diags.Append(d...)
		pointers = append(pointers, pointer)
		revisionIDs[string(p.Kind)+"/"+p.Handle] = types.StringValue(p.RevisionID)
	}
	var d diag.Diagnostics
	m.Pointers, d = types.ListValue(releasePointerType, pointers)
	diags.Append(d...)
	m.RevisionIDs, d = types.MapValue(types.StringType, revisionIDs)
	diags.Append(d...)
	return diags
}
