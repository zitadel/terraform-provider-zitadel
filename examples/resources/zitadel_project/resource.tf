# With a personal access token, the project is owned by the token owner's
# personal team. Other resources take its ID as their project_id.
resource "zitadel_project" "shop" {
  name          = "shop"
  seed_defaults = false # zitadel_release.shop provides the schema and flow

  password_hash = {
    algorithm = "argon2id"
    time      = 3
    memory    = 65536
    threads   = 4
  }
}
