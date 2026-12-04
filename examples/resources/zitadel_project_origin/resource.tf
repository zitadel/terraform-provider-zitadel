resource "zitadel_project_origin" "app" {
  pattern = "https://shop.example.com"
  kind    = "primary"
}

resource "zitadel_project_origin" "previews" {
  pattern = "https://*.preview.shop.example.com"
  kind    = "preview"
}
