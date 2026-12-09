package provider

import (
	"context"
	"strconv"
	"strings"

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
	_ resource.ResourceWithConfigure   = (*variableResource)(nil)
	_ resource.ResourceWithImportState = (*variableResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*variableResource)(nil)
)

func newVariableResource() resource.Resource {
	return &variableResource{}
}

type variableResource struct {
	data *providerData
}

type variableResourceModel struct {
	ProjectID      types.String `tfsdk:"project_id"`
	Name           types.String `tfsdk:"name"`
	Kind           types.String `tfsdk:"kind"`
	Value          types.String `tfsdk:"value"`
	ValueWO        types.String `tfsdk:"value_wo"`
	ValueWOVersion types.String `tfsdk:"value_wo_version"`
}

func (r *variableResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_variable"
}

func (r *variableResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A project variable: a named value that the documents of a `zitadel_release` reference " +
			"as `${{ NAME }}`, such as an IdP's client secret. A variable has a value for primary origins and one " +
			"for preview URLs, and each is a resource of its own.\n\n" +
			"A deployment freezes the values of the variables it uses, so a changed value reaches a primary " +
			"origin with its next `zitadel_deployment`.\n\n" +
			"A secret is given as `value_wo`, which is write-only: Terraform never stores it in the state or a " +
			"plan, and it needs Terraform 1.11 or OpenTofu 1.11 or later. The API never returns it either, so a " +
			"secret changed outside Terraform is not detected. Change `value_wo_version` to write it again.",
		Attributes: map[string]schema.Attribute{
			"project_id": projectIDAttribute(),
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the variable, as documents reference it.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"kind": schema.StringAttribute{
				MarkdownDescription: "Which deployments the value reaches: `primary` for primary origins, `preview` " +
					"for preview URLs. A preview deployment needs a preview value of every variable its release " +
					"references.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{oneOfEnum(api.VariableKind("").AllValues())},
			},
			"value": schema.StringAttribute{
				MarkdownDescription: "A plain value, which documents may reference anywhere and the API returns. " +
					"Not sensitive, so plans show its changes: put a secret in `value_wo`. " +
					"Exactly one of `value` and `value_wo` is required.",
				Optional: true,
				Validators: []validator.String{
					stringvalidator.ExactlyOneOf(path.MatchRoot("value"), path.MatchRoot("value_wo")),
				},
			},
			"value_wo": schema.StringAttribute{
				MarkdownDescription: "A secret value, stored encrypted, which documents may reference only where they " +
					"ask for a secret, such as an IdP's `client_secret`. Write-only: it is written when the " +
					"variable is created and whenever `value_wo_version` changes.",
				Optional:   true,
				Sensitive:  true,
				WriteOnly:  true,
				Validators: []validator.String{stringvalidator.AlsoRequires(path.MatchRoot("value_wo_version"))},
			},
			"value_wo_version": schema.StringAttribute{
				MarkdownDescription: "Any value that changes when `value_wo` does, such as a rotation date, so " +
					"that Terraform writes the secret again.",
				Optional:   true,
				Validators: []validator.String{stringvalidator.AlsoRequires(path.MatchRoot("value_wo"))},
			},
		},
	}
}

func (r *variableResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configuredProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *variableResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	r.data.planDefaultProjectID(ctx, req, resp)
}

func (r *variableResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan variableResourceModel
	var secret types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("value_wo"), &secret)...)
	projectID := r.data.projectIDOrDefault(plan.ProjectID, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ProjectID = types.StringValue(projectID)
	if err := r.set(ctx, &plan, secret); err != nil {
		resp.Diagnostics.AddError("Cannot set the variable", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *variableResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan variableResourceModel
	var secret types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("value_wo"), &secret)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.set(ctx, &plan, secret); err != nil {
		resp.Diagnostics.AddError("Cannot set the variable", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// set writes the variable m describes, replacing the value it had: secret,
// the configured value_wo, when it is set, or else m's plain value.
func (r *variableResource) set(ctx context.Context, m *variableResourceModel, secret types.String) error {
	input := api.NewVariableScalarVariableInput(api.NewStringVariableScalar(m.Value.ValueString()))
	if !secret.IsNull() {
		input = api.NewSecretVariableInputVariableInput(api.SecretVariableInput{
			Value: api.NewStringVariableScalar(secret.ValueString()), Secret: true,
		})
	}
	_, err := successResponse[*api.VariablesByKind](r.data.client.SetVariables(ctx,
		api.UpdateVariablesRequest{m.Name.ValueString(): input},
		api.SetVariablesParams{ProjectID: api.ProjectID(m.ProjectID.ValueString()), Kind: optVariableKind(m.Kind)}))
	return err
}

func (r *variableResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state variableResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	byKind, err := successResponse[*api.VariableByKind](r.data.client.GetVariable(ctx, api.GetVariableParams{
		ProjectID:    api.ProjectID(state.ProjectID.ValueString()),
		VariableName: api.VariableName(state.Name.ValueString()),
		Kind:         optVariableKind(state.Kind),
	}))
	if gone, err := r.data.objectGone(ctx, state.ProjectID.ValueString(), err); gone {
		resp.State.RemoveResource(ctx)
		return
	} else if err != nil {
		resp.Diagnostics.AddError("Cannot read the variable", err.Error())
		return
	}

	variable, ok := byKind.Primary.Get()
	if state.Kind.ValueString() == string(api.VariableKindPreview) {
		variable, ok = byKind.Preview.Get()
	}
	if !ok {
		resp.State.RemoveResource(ctx)
		return
	}
	switch variable.Type {
	case api.SecretVariableVariable:
		// The value is not returned. A secret where a plain value was
		// written shows as a removed value, which the next apply writes.
		state.Value = types.StringNull()
	case api.VariableScalarVariable:
		// A plain value where a secret was written shows as a value the
		// configuration does not have, so the next apply writes the secret.
		state.Value = types.StringValue(scalarString(variable.VariableScalar))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *variableResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state variableResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := successResponse[*api.DeleteVariableNoContent](r.data.client.DeleteVariable(ctx, api.DeleteVariableParams{
		ProjectID:    api.ProjectID(state.ProjectID.ValueString()),
		VariableName: api.VariableName(state.Name.ValueString()),
		Kind:         optVariableKind(state.Kind),
	}))
	if gone, err := r.data.objectGone(ctx, state.ProjectID.ValueString(), err); !gone && err != nil {
		resp.Diagnostics.AddError("Cannot delete the variable", err.Error())
	}
}

// ImportState takes `<project_id>:<name>:<kind>`. The value of a secret
// cannot be imported: set value_wo and value_wo_version in the
// configuration, and the next apply writes it.
func (r *variableResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, ":")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		resp.Diagnostics.AddError("Invalid import ID", "Expected <project_id>:<name>:<kind>, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("kind"), parts[2])...)
}

func optVariableKind(kind types.String) api.OptVariableKind {
	if kind.IsNull() || kind.IsUnknown() {
		return api.OptVariableKind{}
	}
	return api.NewOptVariableKind(api.VariableKind(kind.ValueString()))
}

// scalarString is a variable's scalar value as the string the resource holds.
func scalarString(s api.VariableScalar) string {
	switch s.Type {
	case api.Float64VariableScalar:
		return strconv.FormatFloat(s.Float64, 'f', -1, 64)
	case api.BoolVariableScalar:
		return strconv.FormatBool(s.Bool)
	default:
		return s.String
	}
}
