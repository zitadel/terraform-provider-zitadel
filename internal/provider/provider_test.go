package provider

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"go.zitadel.com/zitadel/v5/api"
)

// The acceptance tests run against the Zitadel deployment at ZITADEL_URL.
// Every test creates a project of its own, without a credential, so the
// deployment needs no setup: a local server started with `zitadel start`, or
// from a nextgen checkout with `pnpm run server`, will do.

var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"zitadel": providerserver.NewProtocol6WithError(New("test")()),
}

func testAccPreCheck(t *testing.T) {
	t.Helper()
	if os.Getenv(envURL) == "" {
		t.Fatalf("%s must be set for acceptance tests", envURL)
	}
}

// testAccProject is a new project on the test deployment, and the project
// secret that manages it.
type testAccProject struct {
	ID     string
	Secret string
}

func newTestAccProject(t *testing.T, seedDefaults bool) testAccProject {
	t.Helper()
	// resource.Test skips without TF_ACC, but only after this has created a
	// project, which the API cannot delete.
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance tests are skipped unless TF_ACC is set")
	}
	client, err := api.New(os.Getenv(envURL), bearerToken(""))
	if err != nil {
		t.Fatal(err)
	}
	created, err := successResponse[*api.CreateProjectResponse](client.CreateProject(context.Background(), &api.CreateProjectRequest{
		Name:         "terraform-acceptance-" + t.Name(),
		Origins:      []api.ProjectOrigin{},
		SeedDefaults: api.NewOptBool(seedDefaults),
	}))
	if err != nil {
		t.Fatalf("cannot create the test project: %v", err)
	}
	return testAccProject{ID: created.ID, Secret: created.ProjectSecret}
}

// client is an API client that manages the project, for a test to act on it
// outside Terraform.
func (p testAccProject) client(t *testing.T) *api.Client {
	t.Helper()
	client, err := api.New(os.Getenv(envURL), bearerToken(p.Secret))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// providerConfig is the provider block that manages the project.
func (p testAccProject) providerConfig() string {
	return fmt.Sprintf(`
provider "zitadel" {
  token      = %q
  project_id = %q
}
`, p.Secret, p.ID)
}
