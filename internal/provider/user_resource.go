package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/go-faster/jx"
	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.zitadel.com/zitadel/v5/api"
)

var (
	_ resource.ResourceWithConfigure      = (*userResource)(nil)
	_ resource.ResourceWithImportState    = (*userResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*userResource)(nil)
	_ resource.ResourceWithValidateConfig = (*userResource)(nil)
)

func newUserResource() resource.Resource {
	return &userResource{}
}

type userResource struct {
	data *providerData
}

type userResourceModel struct {
	ProjectID  types.String         `tfsdk:"project_id"`
	ID         types.String         `tfsdk:"id"`
	Schema     types.String         `tfsdk:"schema"`
	Attributes jsontypes.Normalized `tfsdk:"attributes"`
	Identifier types.String         `tfsdk:"identifier"`
	Status     types.String         `tfsdk:"status"`
	CreatedAt  types.String         `tfsdk:"created_at"`
}

func (r *userResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user"
}

func (r *userResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A user of a project, whose attributes satisfy a user schema.\n\n" +
			"Credentials are not attributes: a user sets their password or passkey through the login.",
		Attributes: map[string]schema.Attribute{
			"project_id": projectIDAttribute(),
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of the user.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"schema": schema.StringAttribute{
				MarkdownDescription: "The ID of the user schema revision the attributes satisfy, such as " +
					"`zitadel_release.this.revision_ids[\"schema/human-user\"]`. Changing it moves the user to that " +
					"revision, which must be a revision of the user's current schema.",
				Required: true,
			},
			"attributes": schema.StringAttribute{
				MarkdownDescription: "The user's attributes, as a JSON object such as " +
					"`jsonencode({ email = \"ada@example.com\" })`. Property names and types come from the schema.",
				Required:   true,
				CustomType: jsontypes.NormalizedType{},
			},
			"identifier": schema.StringAttribute{
				MarkdownDescription: "The value of the attribute the schema designates as the user's identifier " +
					"(`x-identifier`), such as the email address.",
				Computed: true,
			},
			"status": schema.StringAttribute{
				MarkdownDescription: "The status of the user: `active`, `suspended` or `deactivated`.",
				Computed:            true,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the user was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *userResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configuredProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *userResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	r.data.planDefaultProjectID(ctx, req, resp)
}

// ValidateConfig refuses attributes the API would store differently from how
// they are written, as it keeps them flattened to dotted paths: a member
// named with a dot comes back nested, an empty object not at all, and null
// removes a member rather than storing it.
func (r *userResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config userResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || config.Attributes.IsNull() || config.Attributes.IsUnknown() {
		return
	}
	var attributes map[string]any
	if err := json.Unmarshal([]byte(config.Attributes.ValueString()), &attributes); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("attributes"), "Invalid attributes",
			fmt.Sprintf("attributes must be a JSON object: %s", err))
		return
	}
	var check func(object map[string]any, at string)
	check = func(object map[string]any, at string) {
		for _, name := range slices.Sorted(maps.Keys(object)) {
			member := at + name
			var problem string
			switch value := object[name].(type) {
			case nil:
				problem = "is null: leave the member out instead"
			case map[string]any:
				if len(value) == 0 {
					problem = "is an empty object, which the API does not store: leave the member out instead"
				}
				check(value, member+".")
			}
			if strings.Contains(name, ".") {
				problem = "has a dot in its name, which the API reads as nesting"
			}
			if problem != "" {
				resp.Diagnostics.AddAttributeError(path.Root("attributes"), "Attribute not stored as written",
					fmt.Sprintf("The attribute %s %s.", member, problem))
			}
		}
	}
	check(attributes, "")
}

func (r *userResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan userResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	projectID := r.data.projectIDOrDefault(plan.ProjectID, &resp.Diagnostics)
	attributes := decodeAttributes(plan.Attributes, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	user, err := successResponse[*api.User](r.data.client.CreateUser(ctx,
		&api.CreateUserRequest{Schema: plan.Schema.ValueString(), Attributes: api.CreateUserRequestAttributes(attributes)},
		api.CreateUserParams{ProjectID: api.ProjectID(projectID)}))
	if err != nil {
		resp.Diagnostics.AddError("Cannot create the user", err.Error())
		return
	}
	plan.ProjectID = types.StringValue(projectID)
	resp.Diagnostics.Append(plan.setFromAPI(user)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *userResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state userResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	user, err := successResponse[*api.User](r.data.client.GetUser(ctx, api.GetUserParams{UserID: api.UserID(state.ID.ValueString())}))
	if err == nil && user.Metadata.Status == api.UserMetadataStatusPendingPurge {
		resp.State.RemoveResource(ctx)
		return
	}
	if gone, err := r.data.objectGone(ctx, state.ProjectID.ValueString(), err); gone {
		resp.State.RemoveResource(ctx)
		return
	} else if err != nil {
		resp.Diagnostics.AddError("Cannot read the user", err.Error())
		return
	}
	resp.Diagnostics.Append(state.setFromAPI(user)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update sends the API the merge patch (RFC 7386) that turns the user's
// attributes into the planned ones, and the schema if it changed.
func (r *userResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state userResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Decoded as the API decodes them, numbers as float64, so that only
	// changes the API would see make the patch.
	var planned, current map[string]any
	if err := json.Unmarshal([]byte(plan.Attributes.ValueString()), &planned); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("attributes"), "Invalid attributes", err.Error())
		return
	}
	if err := json.Unmarshal([]byte(state.Attributes.ValueString()), &current); err != nil {
		resp.Diagnostics.AddError("Cannot read the user's attributes from the state", err.Error())
		return
	}

	request := &api.PatchUserRequest{}
	if patch := mergePatch(current, planned); len(patch) > 0 {
		members := api.PatchUserRequestAttributes{}
		for name, value := range patch {
			encoded, err := json.Marshal(value)
			if err != nil {
				resp.Diagnostics.AddError("Cannot encode the user's attributes", err.Error())
				return
			}
			members[name] = jx.Raw(encoded)
		}
		request.Attributes = api.NewOptPatchUserRequestAttributes(members)
	}
	if plan.Schema.ValueString() != state.Schema.ValueString() {
		request.Schema = api.NewOptString(plan.Schema.ValueString())
	}
	if !request.Attributes.IsSet() && !request.Schema.IsSet() {
		// Only the spelling of the attributes changed: the API refuses an
		// empty patch, and there is nothing to send.
		plan.ID, plan.Identifier, plan.Status, plan.CreatedAt = state.ID, state.Identifier, state.Status, state.CreatedAt
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}

	user, err := successResponse[*api.User](r.data.client.UpdateUser(ctx, request,
		api.UpdateUserParams{UserID: api.UserID(state.ID.ValueString())}))
	if err != nil {
		resp.Diagnostics.AddError("Cannot update the user", err.Error())
		return
	}
	resp.Diagnostics.Append(plan.setFromAPI(user)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *userResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state userResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := successResponse[*api.DeleteUserNoContent](r.data.client.DeleteUser(ctx,
		api.DeleteUserParams{UserID: api.UserID(state.ID.ValueString())}))
	if gone, err := r.data.objectGone(ctx, state.ProjectID.ValueString(), err); !gone && err != nil {
		resp.Diagnostics.AddError("Cannot delete the user", err.Error())
	}
}

// ImportState takes `<project_id>:<user_id>`.
func (r *userResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	projectID, userID, err := splitImportID(req.ID, "user_id")
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), projectID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), userID)...)
}

func (m *userResourceModel) setFromAPI(user *api.User) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(string(user.ID))
	if !sameBuiltinSchema(m.Schema.ValueString(), user.Schema) {
		m.Schema = types.StringValue(user.Schema)
	}
	m.Identifier = types.StringNull()
	if identifier, ok := user.Identifier.Get(); ok {
		m.Identifier = types.StringValue(identifier)
	}
	m.Status = types.StringValue(string(user.Metadata.Status))
	m.CreatedAt = rfc3339Value(user.Metadata.CreatedAt)

	attributes, err := encodeAttributes(user.Attributes)
	if err != nil {
		diags.AddError("Cannot encode the user's attributes", err.Error())
		return diags
	}
	// The framework keeps the configuration's spelling of semantically equal
	// JSON, so formatting alone shows no difference.
	m.Attributes = jsontypes.NewNormalizedValue(attributes)
	return diags
}

// decodeAttributes splits a JSON object into its members, as the API's
// attribute maps take them.
func decodeAttributes(value jsontypes.Normalized, diags *diag.Diagnostics) map[string]jx.Raw {
	if value.IsNull() || value.IsUnknown() {
		return map[string]jx.Raw{}
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal([]byte(value.ValueString()), &members); err != nil {
		diags.AddAttributeError(path.Root("attributes"), "Invalid attributes",
			fmt.Sprintf("attributes must be a JSON object: %s", err))
		return nil
	}
	attributes := make(map[string]jx.Raw, len(members))
	for name, member := range members {
		attributes[name] = jx.Raw(member)
	}
	return attributes
}

// encodeAttributes joins attribute members into the JSON object they are
// members of: the inverse of decodeAttributes.
func encodeAttributes(attributes map[string]jx.Raw) (string, error) {
	members := make(map[string]json.RawMessage, len(attributes))
	for name, member := range attributes {
		members[name] = json.RawMessage(member)
	}
	encoded, err := json.Marshal(members)
	return string(encoded), err
}

// mergePatch returns the merge patch (RFC 7386) that turns the JSON object
// from into to: the members that differ, a nested object as a patch of its
// own, and null for each member to does not have.
func mergePatch(from, to map[string]any) map[string]any {
	patch := map[string]any{}
	for name, value := range to {
		old, ok := from[name]
		oldObject, oldIsObject := old.(map[string]any)
		object, isObject := value.(map[string]any)
		switch {
		case !ok:
			patch[name] = value
		case oldIsObject && isObject:
			if nested := mergePatch(oldObject, object); len(nested) > 0 {
				patch[name] = nested
			}
		case !reflect.DeepEqual(old, value):
			patch[name] = value
		}
	}
	for name := range from {
		if _, ok := to[name]; !ok {
			patch[name] = nil
		}
	}
	return patch
}

// builtinSchemaBases are the URL bases the API's built-in user schemas have
// been published under. The API takes a built-in schema under any of them,
// and answers with the base it is configured with.
var builtinSchemaBases = []string{"https://zitadel.com/schemas/v1/", "https://nextgen.com/api/schemas/"}

// sameBuiltinSchema reports whether the schema URLs a and b name the same
// built-in schema under different bases.
func sameBuiltinSchema(a, b string) bool {
	if a == b {
		return true
	}
	for _, base := range builtinSchemaBases {
		if name, ok := strings.CutPrefix(a, base); ok {
			return strings.HasSuffix(b, "/"+name)
		}
		if name, ok := strings.CutPrefix(b, base); ok {
			return strings.HasSuffix(a, "/"+name)
		}
	}
	return false
}
