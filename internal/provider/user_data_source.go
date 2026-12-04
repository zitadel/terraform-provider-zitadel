package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.zitadel.com/zitadel/v5/api"
)

var (
	_ datasource.DataSourceWithConfigure        = (*userDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*userDataSource)(nil)
)

func newUserDataSource() datasource.DataSource {
	return &userDataSource{}
}

type userDataSource struct {
	data *providerData
}

type userDataSourceModel struct {
	ProjectID  types.String         `tfsdk:"project_id"`
	ID         types.String         `tfsdk:"id"`
	Identifier types.String         `tfsdk:"identifier"`
	Schema     types.String         `tfsdk:"schema"`
	Attributes jsontypes.Normalized `tfsdk:"attributes"`
	Status     types.String         `tfsdk:"status"`
	CreatedAt  types.String         `tfsdk:"created_at"`
}

func (d *userDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user"
}

func (d *userDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads a user of a project, by its ID or by its identifier, such as its email address.",
		Attributes: map[string]schema.Attribute{
			"project_id": schema.StringAttribute{
				MarkdownDescription: "The project of the user. Defaults to the provider's `project_id`.",
				Optional:            true,
				Computed:            true,
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of the user. Exactly one of `id` and `identifier` is set.",
				Optional:            true,
				Computed:            true,
			},
			"identifier": schema.StringAttribute{
				MarkdownDescription: "The value of the attribute the user's schema designates as its identifier " +
					"(`x-identifier`), such as the email address, matched ignoring case. Exactly one of `id` and " +
					"`identifier` is set.",
				Optional: true,
				Computed: true,
			},
			"schema": schema.StringAttribute{
				MarkdownDescription: "The ID of the user schema revision the user's attributes satisfy.",
				Computed:            true,
			},
			"attributes": schema.StringAttribute{
				MarkdownDescription: "The user's attributes, as a JSON object.",
				Computed:            true,
				CustomType:          jsontypes.NormalizedType{},
			},
			"status": schema.StringAttribute{
				MarkdownDescription: "The status of the user: `active`, `suspended`, `deactivated` or `pending_purge`.",
				Computed:            true,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the user was created.",
				Computed:            true,
			},
		},
	}
}

func (d *userDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("identifier")),
	}
}

func (d *userDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.data = configuredProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *userDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config userDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	projectID := d.data.projectIDOrDefault(config.ProjectID, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	var user *api.User
	var err error
	if !config.ID.IsNull() {
		user, err = successResponse[*api.User](d.data.client.GetUser(ctx, api.GetUserParams{UserID: api.UserID(config.ID.ValueString())}))
	} else {
		user, err = d.userWithIdentifier(ctx, projectID, config.Identifier.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the user", err.Error())
		return
	}

	attributes, err := encodeAttributes(user.Attributes)
	if err != nil {
		resp.Diagnostics.AddError("Cannot encode the user's attributes", err.Error())
		return
	}
	state := userDataSourceModel{
		ProjectID:  types.StringValue(projectID),
		ID:         types.StringValue(string(user.ID)),
		Identifier: types.StringNull(),
		Schema:     types.StringValue(user.Schema),
		Attributes: jsontypes.NewNormalizedValue(attributes),
		Status:     types.StringValue(string(user.Metadata.Status)),
		CreatedAt:  rfc3339Value(user.Metadata.CreatedAt),
	}
	if identifier, ok := user.Identifier.Get(); ok {
		state.Identifier = types.StringValue(identifier)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// userWithIdentifier finds the user of the project whose identifier is
// identifier. The API filters identifiers only by their start, ignoring
// case, so the exact match is picked from the users it returns.
func (d *userDataSource) userWithIdentifier(ctx context.Context, projectID, identifier string) (*api.User, error) {
	request := &api.QueryUsersRequest{
		Limit: api.NewOptLimit(100),
		Filter: []api.QueryUsersRequestFilterItem{{
			Field:     api.UserFilterFieldIdentifier,
			Operation: api.FilterOperationStartsWith,
			Value:     api.NewOptFilterValue(api.NewStringFilterValue(identifier)),
		}},
	}
	params := api.QueryUsersParams{ProjectID: api.NewOptProjectID(api.ProjectID(projectID))}
	for {
		page, err := successResponse[*api.QueryUsersResponse](d.data.client.QueryUsers(ctx, request, params))
		if err != nil {
			return nil, err
		}
		for i, user := range page.Users {
			if candidate, ok := user.Identifier.Get(); ok && strings.EqualFold(candidate, identifier) {
				return &page.Users[i], nil
			}
		}
		next, ok := page.NextPageToken.Get()
		if !ok {
			return nil, fmt.Errorf("no user of project %s has the identifier %q", projectID, identifier)
		}
		request.PageToken = api.NewOptNilPageToken(next)
	}
}
