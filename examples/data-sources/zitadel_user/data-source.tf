data "zitadel_user" "ada" {
  identifier = "ada@example.com"
}

output "ada_attributes" {
  value = jsondecode(data.zitadel_user.ada.attributes)
}
