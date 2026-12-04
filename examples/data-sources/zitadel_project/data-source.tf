# The provider's project.
data "zitadel_project" "current" {}

output "primary_origins" {
  value = [for o in data.zitadel_project.current.origins : o.pattern if o.kind == "primary"]
}
