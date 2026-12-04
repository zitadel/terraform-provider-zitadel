resource "zitadel_team_membership" "ada_acme" {
  team_id = zitadel_team.acme.id
  user_id = zitadel_user.ada.id
}
