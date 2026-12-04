package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccGrant(t *testing.T) {
	project := newTestAccProject(t, true)
	config := func(relation string) string {
		return project.providerConfig() + `
resource "zitadel_team" "customer" {
  name = "customer"
}

resource "zitadel_grant" "customer" {
  relation   = "` + relation + `"
  team_id    = zitadel_team.customer.id
  expires_at = "2099-01-01T00:00:00Z"
}
`
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("viewer"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("zitadel_grant.customer", "id"),
					resource.TestCheckResourceAttr("zitadel_grant.customer", "relation", "viewer"),
					resource.TestCheckResourceAttrPair("zitadel_grant.customer", "team_id", "zitadel_team.customer", "id"),
				),
			},
			{
				// A grant cannot change: a new relation replaces it.
				Config: config("editor"),
				Check:  resource.TestCheckResourceAttr("zitadel_grant.customer", "relation", "editor"),
			},
			{
				ResourceName:      "zitadel_grant.customer",
				ImportState:       true,
				ImportStateIdFunc: importID("zitadel_grant.customer", project.ID),
				ImportStateVerify: true,
			},
		},
	})
}
