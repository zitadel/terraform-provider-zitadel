package provider

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"go.zitadel.com/zitadel/v5/api"
)

// TestAccPreviewDeployment deploys a release to a preview URL, with a
// variable value for previews only, and ends the preview on destroy.
func TestAccPreviewDeployment(t *testing.T) {
	project := newTestAccProject(t, false)
	testdata, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	config := func(secret, version string) string {
		return project.providerConfig() + fmt.Sprintf(`
resource "zitadel_project_origin" "previews" {
  pattern = "https://*.preview.example.com"
  kind    = "preview"
}

resource "zitadel_variable" "preview_secret" {
  name             = "PREVIEW_SECRET"
  kind             = "preview"
  value_wo         = %[3]q
  value_wo_version = %[4]q
}

resource "zitadel_release" "this" {
  schemas          = [file(%[1]q)]
  flow_definitions = [file(%[2]q)]
}

resource "zitadel_deployment" "preview" {
  release_id   = zitadel_release.this.id
  preview_urls = ["https://pr-1.preview.example.com"]
  ttl          = "P1D"
  depends_on   = [zitadel_project_origin.previews, zitadel_variable.preview_secret]
}
`, filepath.Join(testdata, "human-user.json"), filepath.Join(testdata, "default-login.json"), secret, version)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("one", "1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zitadel_deployment.preview", "kind", "preview"),
					resource.TestCheckResourceAttr("zitadel_deployment.preview", "status", "live"),
					resource.TestCheckResourceAttr("zitadel_deployment.preview", "targets.0", "https://pr-1.preview.example.com"),
					// Write-only: the secret is not in the state.
					resource.TestCheckNoResourceAttr("zitadel_variable.preview_secret", "value_wo"),
					resource.TestCheckNoResourceAttr("zitadel_variable.preview_secret", "value"),
				),
			},
			{
				// A secret's value is not read back: a new version writes it.
				Config: config("two", "2"),
				Check:  resource.TestCheckResourceAttr("zitadel_variable.preview_secret", "value_wo_version", "2"),
			},
			{
				// Another deployment takes over the preview URL: the plan
				// deploys the release again.
				PreConfig: func() {
					deployPreviewOutOfBand(t, project, "https://pr-1.preview.example.com")
				},
				Config:             config("two", "2"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: config("two", "2"),
				Check:  resource.TestCheckResourceAttr("zitadel_deployment.preview", "status", "live"),
			},
			{
				ResourceName:                         "zitadel_variable.preview_secret",
				ImportState:                          true,
				ImportStateId:                        project.ID + ":PREVIEW_SECRET:preview",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "name",
				ImportStateVerifyIgnore:              []string{"value_wo_version"},
			},
		},
	})
}

// deployPreviewOutOfBand deploys the project's newest release to the preview
// URL, as `zitadel deploy` would, outside Terraform.
func deployPreviewOutOfBand(t *testing.T, project testAccProject, url string) {
	t.Helper()
	ctx := context.Background()
	client := project.client(t)
	releases, err := successResponse[*api.ListReleasesResponse](client.ListReleases(ctx,
		api.ListReleasesParams{ProjectID: api.ProjectID(project.ID)}))
	if err != nil || len(releases.Releases) == 0 {
		t.Fatalf("cannot list the releases: %v", err)
	}
	res, err := client.CreateDeployment(ctx, &api.CreateDeploymentRequest{
		ReleaseID: api.NewOptReleaseID(releases.Releases[0].ID),
		Targets:   api.NewDeploymentPreviewUrlsDeploymentTargetsRequest([]string{url}),
		Message:   api.NewOptString("out of band"),
	}, api.CreateDeploymentParams{ProjectID: api.ProjectID(project.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.(*api.CreateDeploymentCreated); !ok {
		t.Fatalf("cannot deploy out of band: %v", responseError(res))
	}
}
