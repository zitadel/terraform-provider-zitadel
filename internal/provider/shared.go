package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.zitadel.com/zitadel/v5/api"
)

// configuredProviderData is the providerData that Configure hands a resource
// or data source. It is nil while the provider is not configured yet, as
// during validation.
func configuredProviderData(data any, diags *diag.Diagnostics) *providerData {
	if data == nil {
		return nil
	}
	d, ok := data.(*providerData)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("expected *providerData, got %T", data))
		return nil
	}
	return d
}

// projectIDAttribute is the project_id of a resource that belongs to a
// project. Changing it moves the resource to another project, which the API
// cannot do, so it replaces the resource.
func projectIDAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: "The project the resource belongs to. Defaults to the provider's `project_id`.",
		Optional:            true,
		Computed:            true,
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.RequiresReplace(),
			stringplanmodifier.UseStateForUnknown(),
		},
	}
}

// projectIDOrDefault returns value, or the provider's project_id when value
// is not set. It adds an error to diags when neither is.
func (d *providerData) projectIDOrDefault(value types.String, diags *diag.Diagnostics) string {
	if !value.IsNull() && !value.IsUnknown() && value.ValueString() != "" {
		return value.ValueString()
	}
	if d.projectID == "" {
		diags.AddAttributeError(path.Root("project_id"), "Missing project_id",
			"Set project_id on the resource, or on the provider.")
	}
	return d.projectID
}

// rfc3339Value is a time of the API as the provider writes it into state.
func rfc3339Value(t time.Time) types.String {
	return types.StringValue(t.UTC().Format(time.RFC3339))
}

// splitImportID splits an import ID of the form `<project_id>:<id>`, where
// idName names the second part in the error.
func splitImportID(importID, idName string) (projectID, id string, err error) {
	projectID, id, ok := strings.Cut(importID, ":")
	if !ok || projectID == "" || id == "" {
		return "", "", fmt.Errorf("expected <project_id>:<%s>, got %q", idName, importID)
	}
	return projectID, id, nil
}

// oneOfEnum validates a string against the values of an API enum, as the
// client generated from the API's spec lists them, such as
// api.ProjectOriginKind("").AllValues().
func oneOfEnum[T ~string](values []T) validator.String {
	allowed := make([]string, 0, len(values))
	for _, v := range values {
		allowed = append(allowed, string(v))
	}
	return stringvalidator.OneOf(allowed...)
}

// objectGone reports whether err says an object of the project was deleted:
// the API answered that it does not exist, and the provider can still read
// the project. A credential that lost access to the project gets the same
// answer for every object in it, so then objectGone returns an error rather
// than letting Terraform forget the object.
func (d *providerData) objectGone(ctx context.Context, projectID string, err error) (bool, error) {
	if !isNotFound(err) {
		return false, err
	}
	_, projectErr := successResponse[*api.ProjectDetailResponse](d.client.GetProject(ctx,
		api.GetProjectParams{ProjectID: api.ProjectID(projectID)}))
	if projectErr != nil {
		return false, fmt.Errorf("%w; the project %s cannot be read either (%v), so the credential may have "+
			"lost access to it, and the object is kept in the state", err, projectID, projectErr)
	}
	return true, nil
}

// planDefaultProjectID plans the provider's project_id for a resource whose
// configuration sets none, so that changing the provider's project_id moves
// the resource, by replacing it, as it moves the resources created after the
// change.
func (d *providerData) planDefaultProjectID(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if d == nil || d.projectID == "" || req.Plan.Raw.IsNull() {
		return
	}
	var configured, planned types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("project_id"), &configured)...)
	resp.Diagnostics.Append(resp.Plan.GetAttribute(ctx, path.Root("project_id"), &planned)...)
	if resp.Diagnostics.HasError() || !configured.IsNull() || planned.ValueString() == d.projectID {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("project_id"), d.projectID)...)
	if !req.State.Raw.IsNull() {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("project_id"))
	}
}

// noSurroundingSpace refuses a value that starts or ends with whitespace,
// which the API trims, so the value would not be what the configuration says.
func noSurroundingSpace() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`^\S(.*\S)?$`),
		"must not be empty or start or end with whitespace, which the API removes")
}
