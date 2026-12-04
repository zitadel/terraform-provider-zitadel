package provider

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"go.zitadel.com/zitadel/v5/api"
)

// TestAccProjectConfiguration configures a project the way a user of the
// provider would: it builds and deploys a release, and manages users and
// teams against the schema the release carries.
func TestAccProjectConfiguration(t *testing.T) {
	project := newTestAccProject(t, false)
	testdata, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}

	config := func(team, givenName string) string {
		schema := "local.schema"
		attributes := `{ email = "ada@example.com" }`
		if givenName != "" {
			schema = `merge(local.schema, { properties = merge(local.schema.properties, { given_name = { type = "string" } }) })`
			attributes = fmt.Sprintf(`{ email = "ada@example.com", given_name = %q }`, givenName)
		}
		return project.providerConfig() + fmt.Sprintf(`
locals {
  schema = jsondecode(file(%[1]q))
}

resource "zitadel_project_origin" "app" {
  pattern = "https://app.example.com"
  kind    = "primary"
}

resource "zitadel_variable" "plain" {
  name  = "GREETING"
  kind  = "primary"
  value = "hello"
}

resource "zitadel_variable" "secret" {
  name             = "IDP_SECRET"
  kind             = "primary"
  value_wo         = "s3cret"
  value_wo_version = "1"
}

resource "zitadel_release" "this" {
  schemas          = [jsonencode(%[3]s)]
  flow_definitions = [file(%[2]q)]
  oauth            = jsonencode({ enabled = true })
  message          = "acceptance test"
}

resource "zitadel_deployment" "primary" {
  release_id = zitadel_release.this.id
  message    = "acceptance test"
  depends_on = [zitadel_project_origin.app]
}

resource "zitadel_user" "ada" {
  schema     = zitadel_release.this.revision_ids["schema/human-user"]
  attributes = jsonencode(%[4]s)
}

resource "zitadel_team" "ops" {
  name = %[5]q
}

resource "zitadel_team_membership" "ada_ops" {
  team_id = zitadel_team.ops.id
  user_id = zitadel_user.ada.id
}

data "zitadel_user" "ada" {
  identifier = "ADA@example.com"
  depends_on = [zitadel_user.ada]
}

data "zitadel_team" "ops" {
  name = zitadel_team.ops.name
}

data "zitadel_project" "this" {
  depends_on = [zitadel_project_origin.app]
}
`, filepath.Join(testdata, "human-user.json"), filepath.Join(testdata, "default-login.json"), schema, attributes, team)
	}

	var firstReleaseID string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("ops", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zitadel_release.this", "project_id", project.ID),
					resource.TestCheckResourceAttrSet("zitadel_release.this", "content_hash"),
					resource.TestCheckResourceAttr("zitadel_release.this", "revoked", "false"),
					resource.TestCheckResourceAttr("zitadel_release.this", "pointers.#", "3"),
					resource.TestCheckResourceAttrSet("zitadel_release.this", "revision_ids.oauth/default"),
					resource.TestCheckResourceAttrPair("zitadel_deployment.primary", "release_id", "zitadel_release.this", "id"),
					resource.TestCheckResourceAttr("zitadel_deployment.primary", "status", "live"),
					resource.TestCheckResourceAttr("zitadel_deployment.primary", "kind", "primary"),
					resource.TestCheckResourceAttr("zitadel_deployment.primary", "targets.0", "https://app.example.com"),
					resource.TestCheckResourceAttr("zitadel_user.ada", "identifier", "ada@example.com"),
					resource.TestCheckResourceAttr("zitadel_user.ada", "status", "active"),
					resource.TestCheckResourceAttrPair("data.zitadel_user.ada", "id", "zitadel_user.ada", "id"),
					resource.TestCheckResourceAttrPair("data.zitadel_team.ops", "id", "zitadel_team.ops", "id"),
					resource.TestCheckResourceAttr("data.zitadel_project.this", "id", project.ID),
					resource.TestCheckResourceAttr("data.zitadel_project.this", "origins.0.pattern", "https://app.example.com"),
					func(s *terraform.State) error {
						firstReleaseID = s.RootModule().Resources["zitadel_release.this"].Primary.ID
						return nil
					},
				),
			},
			{
				// A changed schema is a new release, which is deployed again,
				// and the user moves to the new schema revision.
				Config: config("operations", "Ada"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("zitadel_deployment.primary", "release_id", "zitadel_release.this", "id"),
					resource.TestCheckResourceAttr("zitadel_deployment.primary", "status", "live"),
					resource.TestCheckResourceAttrPair("zitadel_user.ada", "schema", "zitadel_release.this", "revision_ids.schema/human-user"),
					resource.TestCheckResourceAttr("zitadel_team.ops", "name", "operations"),
					resource.TestCheckResourceAttrWith("zitadel_release.this", "id", func(id string) error {
						if id == firstReleaseID {
							return fmt.Errorf("a changed schema built the same release %s", id)
						}
						return nil
					}),
				),
			},
			{
				// A rollback outside Terraform replaces Terraform's
				// deployment, which the next plan deploys again.
				PreConfig: func() {
					_, err := successResponse[*api.CreateDeploymentCreated](project.client(t).CreateDeployment(context.Background(),
						&api.CreateDeploymentRequest{
							ReleaseID: api.NewOptReleaseID(api.ReleaseID(firstReleaseID)),
							Targets:   api.NewDeploymentPrimaryTargetDeploymentTargetsRequest(api.DeploymentPrimaryTargetPrimary),
							Reason:    api.NewOptDeploymentReason(api.DeploymentReasonRollback),
						},
						api.CreateDeploymentParams{ProjectID: api.ProjectID(project.ID)}))
					if err != nil {
						t.Fatalf("cannot roll back outside Terraform: %v", err)
					}
				},
				Config:             config("operations", "Ada"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: config("operations", "Ada"),
				Check:  resource.TestCheckResourceAttr("zitadel_deployment.primary", "status", "live"),
			},
			{
				// A primary origin added later serves nothing until the
				// release is deployed again, which the next plan does.
				PreConfig: func() {
					_, err := successResponse[*api.AddOriginResponse](project.client(t).AddProjectOrigin(context.Background(),
						&api.ProjectOrigin{Pattern: "https://eu.example.com", Kind: api.ProjectOriginKindPrimary},
						api.AddProjectOriginParams{ProjectID: api.ProjectID(project.ID)}))
					if err != nil {
						t.Fatalf("cannot add an origin outside Terraform: %v", err)
					}
				},
				Config:             config("operations", "Ada"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: config("operations", "Ada"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zitadel_deployment.primary", "status", "live"),
					resource.TestCheckResourceAttr("zitadel_deployment.primary", "targets.#", "2"),
				),
			},
			{
				ResourceName:                         "zitadel_project_origin.app",
				ImportState:                          true,
				ImportStateId:                        project.ID + ":https://app.example.com",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "pattern",
			},
			{
				ResourceName:                         "zitadel_variable.plain",
				ImportState:                          true,
				ImportStateId:                        project.ID + ":GREETING:primary",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "name",
			},
			{
				ResourceName:      "zitadel_user.ada",
				ImportState:       true,
				ImportStateIdFunc: importID("zitadel_user.ada", project.ID),
				ImportStateVerify: true,
			},
			{
				ResourceName:      "zitadel_team.ops",
				ImportState:       true,
				ImportStateIdFunc: importID("zitadel_team.ops", project.ID),
				ImportStateVerify: true,
			},
			{
				ResourceName: "zitadel_team_membership.ada_ops",
				ImportState:  true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					m := s.RootModule().Resources["zitadel_team_membership.ada_ops"].Primary.Attributes
					return m["team_id"] + ":" + m["user_id"], nil
				},
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "user_id",
			},
			{
				ResourceName:            "zitadel_deployment.primary",
				ImportState:             true,
				ImportStateIdFunc:       importID("zitadel_deployment.primary", project.ID),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"message"},
			},
		},
	})
}

// importID returns the `<project_id>:<id>` import ID of the resource name.
func importID(name, projectID string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		r, ok := s.RootModule().Resources[name]
		if !ok {
			return "", fmt.Errorf("no resource %s in state", name)
		}
		return projectID + ":" + r.Primary.ID, nil
	}
}
