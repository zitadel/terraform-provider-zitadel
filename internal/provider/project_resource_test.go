package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccProject creates a project with a provider that holds no token, so
// the provider manages the project with the secret its creation returned.
func TestAccProject(t *testing.T) {
	config := func(name, passwordHash string) string {
		return `
provider "zitadel" {}

resource "zitadel_project" "this" {
  name          = "` + name + `"
  seed_defaults = false
` + passwordHash + `
}
`
	}
	argon2id := `
  password_hash = {
    algorithm = "argon2id"
    time      = 3
    memory    = 65536
    threads   = 4
  }
`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("acceptance", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("zitadel_project.this", "id"),
					resource.TestCheckResourceAttrSet("zitadel_project.this", "project_secret"),
					resource.TestCheckResourceAttrSet("zitadel_project.this", "preview_secret"),
					resource.TestCheckNoResourceAttr("zitadel_project.this", "owning_team_id"),
					resource.TestCheckNoResourceAttr("zitadel_project.this", "password_hash"),
				),
			},
			{
				Config: config("acceptance renamed", argon2id),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zitadel_project.this", "name", "acceptance renamed"),
					resource.TestCheckResourceAttr("zitadel_project.this", "password_hash.algorithm", "argon2id"),
					resource.TestCheckResourceAttr("zitadel_project.this", "password_hash.memory", "65536"),
				),
			},
			{
				// Back to the server's default method.
				Config: config("acceptance renamed", ""),
				Check:  resource.TestCheckNoResourceAttr("zitadel_project.this", "password_hash"),
			},
		},
	})
}

// TestAccProjectWithProjectSecret creates a project with a provider that
// authenticates with the secret of another project, which cannot reach the
// new one: the provider manages it with its own secret.
func TestAccProjectWithProjectSecret(t *testing.T) {
	other := newTestAccProject(t, false)
	config := func(name string) string {
		return other.providerConfig() + `
resource "zitadel_project" "this" {
  name          = "` + name + `"
  seed_defaults = false
}
`
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("created with a project secret"),
				Check:  resource.TestCheckResourceAttr("zitadel_project.this", "name", "created with a project secret"),
			},
			{
				Config: config("renamed with its own secret"),
				Check:  resource.TestCheckResourceAttr("zitadel_project.this", "name", "renamed with its own secret"),
			},
		},
	})
}

// TestAccProjectPasswordHashValidation refuses, at plan time, hash
// parameters the API would refuse only after creating the project.
func TestAccProjectPasswordHashValidation(t *testing.T) {
	config := func(passwordHash string) string {
		return `
provider "zitadel" {}

resource "zitadel_project" "this" {
  name          = "never created"
  password_hash = ` + passwordHash + `
}
`
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      config(`{ algorithm = "argon2id", time = 3, memory = 65536 }`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`argon2id needs threads`),
			},
			{
				Config:      config(`{ algorithm = "argon2id", time = 3, memory = 65536, threads = 4, cost = 10 }`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`argon2id does not take cost`),
			},
			{
				Config:      config(`{ algorithm = "sha2", rounds = 5000, hash = "sha1" }`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`only sha256 and sha512`),
			},
			{
				Config:      `provider "zitadel" {}` + "\n" + `resource "zitadel_project" "this" { name = "trailing " }`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`start or end with whitespace`),
			},
		},
	})
}
