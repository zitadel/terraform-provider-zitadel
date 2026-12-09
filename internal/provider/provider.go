// Package provider implements the Terraform provider for Zitadel nextgen.
package provider

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/ogen-go/ogen/ogenerrors"
	"go.zitadel.com/zitadel/v5/api"
)

const (
	envURL       = "ZITADEL_URL"
	envToken     = "ZITADEL_TOKEN"
	envProjectID = "ZITADEL_PROJECT_ID"
)

// New returns the provider factory providerserver.Serve takes.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &zitadelProvider{version: version}
	}
}

type zitadelProvider struct {
	version string
}

type providerModel struct {
	URL       types.String `tfsdk:"url"`
	Token     types.String `tfsdk:"token"`
	ProjectID types.String `tfsdk:"project_id"`
}

// providerData is what Configure hands to every resource and data source.
type providerData struct {
	client   *api.Client
	hasToken bool
	// projectID is the provider's project_id, or empty. A resource whose own
	// project_id is not set works on this project.
	projectID string

	// personal caches the answer of tokenIsPersonal once the API gave one.
	personalMu    sync.Mutex
	personal      bool
	personalKnown bool
}

// tokenIsPersonal reports whether the provider's token belongs to a person:
// a personal access token, or an access token issued for one. Otherwise the
// token is a project secret, or there is none, and a project created by
// Terraform is managed with its own secret.
//
// The API is asked, once, the first time a project needs it: getMyUser
// answers a person's token with the person, or with 403 when the token lacks
// user.read, and a project secret with 401, as a request with no credential.
// A personal access token that expired or was revoked is answered 401 too, so
// it is taken for a secret: the projects Terraform created are still managed
// with their own secrets, and every other request fails with its 401.
func (d *providerData) tokenIsPersonal(ctx context.Context) (bool, error) {
	if !d.hasToken {
		return false, nil
	}
	d.personalMu.Lock()
	defer d.personalMu.Unlock()
	if d.personalKnown {
		return d.personal, nil
	}
	res, err := d.client.GetMyUser(ctx, api.GetMyUserParams{})
	if err != nil {
		return false, fmt.Errorf("cannot tell whether the provider's token belongs to a person: %w", err)
	}
	switch res.(type) {
	case *api.User, *api.GetMyUserForbidden:
		d.personal = true
	case *api.GetMyUserUnauthorized:
		d.personal = false
	default:
		return false, fmt.Errorf("cannot tell whether the provider's token belongs to a person: %w", responseError(res))
	}
	d.personalKnown = true
	return d.personal, nil
}

func (p *zitadelProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "zitadel"
	resp.Version = p.version
}

func (p *zitadelProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The Zitadel provider manages projects, their configuration releases and deployments, " +
			"and the users, teams and grants in them, through the Zitadel API.",
		Attributes: map[string]schema.Attribute{
			"url": schema.StringAttribute{
				MarkdownDescription: "The origin of the Zitadel deployment, such as `https://acc.nextgen.zitadel.com` " +
					"or `http://localhost:8080`. The API's path prefix, `/api/v1`, is added to it. " +
					"Can also be set with the `" + envURL + "` environment variable.",
				Optional: true,
			},
			"token": schema.StringAttribute{
				MarkdownDescription: "The bearer token every request is authenticated with: a project secret, which " +
					"acts on its own project, or a personal access token, which acts as its owner on every project the " +
					"owner holds a grant on. Can also be set with the `" + envToken + "` environment variable.",
				Optional:  true,
				Sensitive: true,
			},
			"project_id": schema.StringAttribute{
				MarkdownDescription: "The project a resource works on when it does not set its own `project_id`. " +
					"Can also be set with the `" + envProjectID + "` environment variable.",
				Optional: true,
			},
		},
	}
}

func (p *zitadelProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	url := stringOrEnv(config.URL, envURL)
	token := stringOrEnv(config.Token, envToken)
	projectID := stringOrEnv(config.ProjectID, envProjectID)

	if url == "" {
		resp.Diagnostics.AddAttributeError(path.Root("url"), "Missing Zitadel URL",
			"Set the provider's url, or the "+envURL+" environment variable, to the origin of the Zitadel deployment.")
	}
	if token == "" {
		resp.Diagnostics.AddAttributeWarning(path.Root("token"), "No Zitadel token",
			"Neither the provider's token nor the "+envToken+" environment variable is set, so requests are sent "+
				"without a credential. Only creating a project works without one.")
	}
	if resp.Diagnostics.HasError() {
		return
	}

	httpClient := &http.Client{Transport: userAgentTransport{
		userAgent: "terraform-provider-zitadel/" + p.version,
		next:      http.DefaultTransport,
	}}
	client, err := api.New(url, bearerToken(token), api.WithClient(httpClient))
	if err != nil {
		resp.Diagnostics.AddError("Cannot create the Zitadel API client", err.Error())
		return
	}

	data := &providerData{
		client:    client,
		hasToken:  token != "",
		projectID: projectID,
	}
	resp.ResourceData = data
	resp.DataSourceData = data
}

func (p *zitadelProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		newProjectResource,
		newProjectOriginResource,
		newVariableResource,
		newReleaseResource,
		newDeploymentResource,
		newUserResource,
		newTeamResource,
		newTeamMembershipResource,
		newGrantResource,
	}
}

func (p *zitadelProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		newProjectDataSource,
		newUserDataSource,
		newTeamDataSource,
	}
}

func stringOrEnv(value types.String, env string) string {
	if !value.IsNull() && !value.IsUnknown() {
		return value.ValueString()
	}
	return os.Getenv(env)
}

// bearerToken is the credential of the API's OAuth2 scheme: a project secret
// or a personal access token. The API's other scheme, the session cookie, is
// for a browser signed in through the login, and is skipped.
//
// A token set on the request's context with withToken replaces it for that
// request.
type bearerToken string

func (t bearerToken) OAuth2(ctx context.Context, _ api.OperationName) (api.OAuth2, error) {
	token := string(t)
	if override, ok := ctx.Value(tokenKey{}).(string); ok {
		token = override
	}
	if token == "" {
		return api.OAuth2{}, ogenerrors.ErrSkipClientSecurity
	}
	return api.OAuth2{Token: token}, nil
}

type tokenKey struct{}

// withToken authenticates the requests made with ctx with token instead of
// the provider's token.
func withToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, tokenKey{}, token)
}

func (bearerToken) SessionCookie(context.Context, api.OperationName) (api.SessionCookie, error) {
	return api.SessionCookie{}, ogenerrors.ErrSkipClientSecurity
}

type userAgentTransport struct {
	userAgent string
	next      http.RoundTripper
}

func (t userAgentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("User-Agent", t.userAgent)
	return t.next.RoundTrip(req)
}
