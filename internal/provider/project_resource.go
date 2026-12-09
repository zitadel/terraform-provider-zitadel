package provider

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.zitadel.com/zitadel/v5/api"
)

var (
	_ resource.ResourceWithConfigure      = (*projectResource)(nil)
	_ resource.ResourceWithImportState    = (*projectResource)(nil)
	_ resource.ResourceWithValidateConfig = (*projectResource)(nil)
)

func newProjectResource() resource.Resource {
	return &projectResource{}
}

type projectResource struct {
	data *providerData
}

type projectResourceModel struct {
	ID            types.String       `tfsdk:"id"`
	Name          types.String       `tfsdk:"name"`
	SeedDefaults  types.Bool         `tfsdk:"seed_defaults"`
	PasswordHash  *passwordHashModel `tfsdk:"password_hash"`
	ProjectSecret types.String       `tfsdk:"project_secret"`
	PreviewSecret types.String       `tfsdk:"preview_secret"`
	OwningTeamID  types.String       `tfsdk:"owning_team_id"`
	CreatedAt     types.String       `tfsdk:"created_at"`
}

type passwordHashModel struct {
	Algorithm types.String `tfsdk:"algorithm"`
	Time      types.Int64  `tfsdk:"time"`
	Memory    types.Int64  `tfsdk:"memory"`
	Threads   types.Int64  `tfsdk:"threads"`
	Cost      types.Int64  `tfsdk:"cost"`
	Rounds    types.Int64  `tfsdk:"rounds"`
	Hash      types.String `tfsdk:"hash"`
}

func (r *projectResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project"
}

func (r *projectResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A project: the boundary that holds a product's users, sessions, configuration and " +
			"variables.\n\n" +
			"Created with a personal access token, the project is owned from the start by the token owner's " +
			"personal team. Created without a token, or with a project secret, it has no owning team until " +
			"someone claims it. Unless the provider's token belongs to a person, the provider manages a " +
			"project it created with the project's own `project_secret`, which stays valid after a claim. " +
			"The provider asks the API whose the token is, with `GET /users/me`.\n\n" +
			"The API cannot delete a project: destroying this resource only removes it from the Terraform state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of the project.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the project.",
				Required:            true,
				Validators:          []validator.String{noSurroundingSpace()},
			},
			"seed_defaults": schema.BoolAttribute{
				MarkdownDescription: "Whether the project starts with a default user schema and login flow. " +
					"Only used when the project is created; set it to `false` when a `zitadel_release` provides them.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
			},
			"password_hash": schema.SingleNestedAttribute{
				MarkdownDescription: "The method the project's passwords are hashed with. Leave it out to use the " +
					"server's default. A change rewrites no stored password: each moves to the new method when its " +
					"owner next signs in or sets a password.",
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"algorithm": schema.StringAttribute{
						MarkdownDescription: "The hashing algorithm.",
						Required:            true,
						Validators:          []validator.String{oneOfEnum(api.PasswordHashPolicyAlgorithm("").AllValues())},
					},
					"time":    schema.Int64Attribute{MarkdownDescription: "argon2 passes over memory.", Optional: true},
					"memory":  schema.Int64Attribute{MarkdownDescription: "argon2 memory in KiB.", Optional: true},
					"threads": schema.Int64Attribute{MarkdownDescription: "argon2 lanes.", Optional: true},
					"cost": schema.Int64Attribute{
						MarkdownDescription: "bcrypt cost, or scrypt's log2 of the CPU/memory cost.",
						Optional:            true,
					},
					"rounds": schema.Int64Attribute{MarkdownDescription: "pbkdf2 or sha2 iteration count.", Optional: true},
					"hash": schema.StringAttribute{
						MarkdownDescription: "The underlying hash of pbkdf2 or sha2.",
						Optional:            true,
						Validators:          []validator.String{oneOfEnum(api.PasswordHashPolicyParamsHash("").AllValues())},
					},
				},
			},
			"project_secret": schema.StringAttribute{
				MarkdownDescription: "The secret that authenticates requests that change the project. Only known " +
					"when Terraform created the project, never after an import.",
				Computed:      true,
				Sensitive:     true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"preview_secret": schema.StringAttribute{
				MarkdownDescription: "The secret that authenticates previewing and testing the project. Only known " +
					"when Terraform created the project, never after an import.",
				Computed:      true,
				Sensitive:     true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"owning_team_id": schema.StringAttribute{
				MarkdownDescription: "The team that owns the project, or null while nobody has claimed it.",
				Computed:            true,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the project was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

// ValidateConfig checks that password_hash gives exactly the parameters its
// algorithm takes, which the API checks only after the project is created.
func (r *projectResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config projectResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || config.PasswordHash == nil || config.PasswordHash.Algorithm.IsUnknown() {
		return
	}
	h := config.PasswordHash
	params := map[string]attr.Value{
		"time": h.Time, "memory": h.Memory, "threads": h.Threads, "cost": h.Cost, "rounds": h.Rounds, "hash": h.Hash,
	}
	var takes []string
	switch api.PasswordHashPolicyAlgorithm(h.Algorithm.ValueString()) {
	case api.PasswordHashPolicyAlgorithmArgon2i, api.PasswordHashPolicyAlgorithmArgon2id:
		takes = []string{"time", "memory", "threads"}
	case api.PasswordHashPolicyAlgorithmBcrypt, api.PasswordHashPolicyAlgorithmScrypt:
		takes = []string{"cost"}
	case api.PasswordHashPolicyAlgorithmPbkdf2, api.PasswordHashPolicyAlgorithmSha2:
		takes = []string{"rounds", "hash"}
	default:
		return
	}
	for _, name := range slices.Sorted(maps.Keys(params)) {
		given := !params[name].IsNull()
		if wanted := slices.Contains(takes, name); wanted && !given {
			resp.Diagnostics.AddAttributeError(path.Root("password_hash").AtName(name), "Missing hash parameter",
				fmt.Sprintf("The algorithm %s needs %s. The API fills in no default.", h.Algorithm.ValueString(), name))
		} else if !wanted && given {
			resp.Diagnostics.AddAttributeError(path.Root("password_hash").AtName(name), "Hash parameter not taken",
				fmt.Sprintf("The algorithm %s does not take %s; it takes %s.", h.Algorithm.ValueString(), name,
					strings.Join(takes, ", ")))
		}
	}
	if h.Algorithm.ValueString() == string(api.PasswordHashPolicyAlgorithmSha2) && !h.Hash.IsNull() && !h.Hash.IsUnknown() &&
		h.Hash.ValueString() != string(api.PasswordHashPolicyParamsHashSHA256) &&
		h.Hash.ValueString() != string(api.PasswordHashPolicyParamsHashSha512) {
		resp.Diagnostics.AddAttributeError(path.Root("password_hash").AtName("hash"), "Hash not taken by sha2",
			"sha2 is the crypt(3) scheme, which takes only sha256 and sha512.")
	}
}

func (r *projectResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configuredProviderData(req.ProviderData, &resp.Diagnostics)
}

// authenticated returns ctx for a request about the project in state: the
// provider's token when it belongs to a person, so that the person is who
// acts, or else the project's own secret when Terraform created the project.
// The secret of another project cannot reach this one.
func (r *projectResource) authenticated(ctx context.Context, state *projectResourceModel) (context.Context, error) {
	personal, err := r.data.tokenIsPersonal(ctx)
	if err != nil {
		return nil, err
	}
	if personal || state.ProjectSecret.ValueString() == "" {
		return ctx, nil
	}
	return withToken(ctx, state.ProjectSecret.ValueString()), nil
}

func (r *projectResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Find out whose the token is before creating anything: the project is
	// set up after it is created, with the credential this decides.
	if _, err := r.data.tokenIsPersonal(ctx); err != nil {
		resp.Diagnostics.AddError("Cannot create the project", err.Error())
		return
	}
	created, err := successResponse[*api.CreateProjectResponse](r.data.client.CreateProject(ctx, &api.CreateProjectRequest{
		Name:         plan.Name.ValueString(),
		Origins:      []api.ProjectOrigin{},
		SeedDefaults: api.NewOptBool(plan.SeedDefaults.ValueBool()),
	}))
	if err != nil {
		resp.Diagnostics.AddError("Cannot create the project", err.Error())
		return
	}
	plan.ID = types.StringValue(created.ID)
	plan.ProjectSecret = types.StringValue(created.ProjectSecret)
	plan.PreviewSecret = types.StringValue(created.PreviewSecret)
	plan.CreatedAt = rfc3339Value(created.CreatedAt)
	plan.OwningTeamID = types.StringNull()
	if team, ok := created.TeamID.Get(); ok {
		plan.OwningTeamID = types.StringValue(string(team))
	}
	// Save the secrets before anything else can fail: they are never returned
	// again. The password hash is not set yet, so it is saved as unset.
	passwordHash := plan.PasswordHash
	plan.PasswordHash = nil
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.PasswordHash = passwordHash

	// createProject takes no password hash: it is set by an update, which
	// also answers the project as getProject does.
	patch := &api.PatchProjectRequest{Name: api.NewOptNilString(plan.Name.ValueString())}
	if plan.PasswordHash != nil {
		patch.PasswordHash = api.NewOptNilPasswordHashPolicy(plan.PasswordHash.toAPI())
	}
	authCtx, err := r.authenticated(ctx, &plan)
	if err != nil {
		resp.Diagnostics.AddError("Cannot set up the created project", err.Error())
		return
	}
	project, err := successResponse[*api.ProjectDetailResponse](r.data.client.UpdateProject(authCtx,
		patch, api.UpdateProjectParams{ProjectID: api.ProjectID(created.ID)}))
	if err != nil {
		// Terraform marks the project tainted, and replacing it would leave
		// it behind, as the API cannot delete it.
		resp.Diagnostics.AddError("Cannot set up the created project",
			fmt.Sprintf("The project %s was created, but setting its name and password hash failed: %v\n\n"+
				"Terraform now marks it tainted, and replacing it would create another project, as the API cannot "+
				"delete this one. Fix the cause, then keep this project with `terraform untaint <address>` and "+
				"apply again.", created.ID, err))
		return
	}
	plan.setFromAPI(project)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// A project cannot be deleted, so not finding it means the credential
	// cannot see it: that is an error, not a reason to forget the project.
	authCtx, err := r.authenticated(ctx, &state)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the project", err.Error())
		return
	}
	project, err := successResponse[*api.ProjectDetailResponse](r.data.client.GetProject(authCtx,
		api.GetProjectParams{ProjectID: api.ProjectID(state.ID.ValueString())}))
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the project", err.Error())
		return
	}
	state.setFromAPI(project)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *projectResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state projectResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	patch := &api.PatchProjectRequest{Name: api.NewOptNilString(plan.Name.ValueString())}
	if plan.PasswordHash != nil {
		patch.PasswordHash = api.NewOptNilPasswordHashPolicy(plan.PasswordHash.toAPI())
	} else if state.PasswordHash != nil {
		patch.PasswordHash.SetToNull()
	}
	authCtx, err := r.authenticated(ctx, &state)
	if err != nil {
		resp.Diagnostics.AddError("Cannot update the project", err.Error())
		return
	}
	project, err := successResponse[*api.ProjectDetailResponse](r.data.client.UpdateProject(authCtx,
		patch, api.UpdateProjectParams{ProjectID: api.ProjectID(state.ID.ValueString())}))
	if err != nil {
		resp.Diagnostics.AddError("Cannot update the project", err.Error())
		return
	}
	plan.setFromAPI(project)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The project still exists",
		"The Zitadel API cannot delete a project, so it was only removed from the Terraform state.")
}

func (r *projectResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("seed_defaults"), true)...)
}

func (m *projectResourceModel) setFromAPI(p *api.ProjectDetailResponse) {
	m.ID = types.StringValue(p.ID)
	m.Name = types.StringValue(p.Name)
	m.CreatedAt = rfc3339Value(p.CreatedAt)
	if team, ok := p.OwningTeamID.Get(); ok {
		m.OwningTeamID = types.StringValue(string(team))
	} else {
		m.OwningTeamID = types.StringNull()
	}
	if policy, ok := p.PasswordHash.Get(); ok {
		m.PasswordHash = passwordHashFromAPI(policy)
	} else {
		m.PasswordHash = nil
	}
}

func (m *passwordHashModel) toAPI() api.PasswordHashPolicy {
	policy := api.PasswordHashPolicy{Algorithm: api.PasswordHashPolicyAlgorithm(m.Algorithm.ValueString())}
	if !m.Time.IsNull() {
		policy.Params.Time = api.NewOptInt(int(m.Time.ValueInt64()))
	}
	if !m.Memory.IsNull() {
		policy.Params.Memory = api.NewOptInt(int(m.Memory.ValueInt64()))
	}
	if !m.Threads.IsNull() {
		policy.Params.Threads = api.NewOptInt(int(m.Threads.ValueInt64()))
	}
	if !m.Cost.IsNull() {
		policy.Params.Cost = api.NewOptInt(int(m.Cost.ValueInt64()))
	}
	if !m.Rounds.IsNull() {
		policy.Params.Rounds = api.NewOptInt(int(m.Rounds.ValueInt64()))
	}
	if !m.Hash.IsNull() {
		policy.Params.Hash = api.NewOptPasswordHashPolicyParamsHash(api.PasswordHashPolicyParamsHash(m.Hash.ValueString()))
	}
	return policy
}

func passwordHashFromAPI(p api.PasswordHashPolicy) *passwordHashModel {
	optInt := func(o api.OptInt) types.Int64 {
		if v, ok := o.Get(); ok {
			return types.Int64Value(int64(v))
		}
		return types.Int64Null()
	}
	m := &passwordHashModel{
		Algorithm: types.StringValue(string(p.Algorithm)),
		Time:      optInt(p.Params.Time),
		Memory:    optInt(p.Params.Memory),
		Threads:   optInt(p.Params.Threads),
		Cost:      optInt(p.Params.Cost),
		Rounds:    optInt(p.Params.Rounds),
		Hash:      types.StringNull(),
	}
	if h, ok := p.Params.Hash.Get(); ok {
		m.Hash = types.StringValue(string(h))
	}
	return m
}
