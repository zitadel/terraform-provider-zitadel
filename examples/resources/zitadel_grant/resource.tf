# Lets the members of a team administer the project.
resource "zitadel_grant" "acme_admins" {
  relation = "admin"
  team_id  = zitadel_team.acme.id
}

# A time-limited read-only grant for a user.
resource "zitadel_grant" "auditor" {
  relation   = "viewer"
  user_id    = zitadel_user.ada.id
  expires_at = "2027-06-30T00:00:00Z"
}
