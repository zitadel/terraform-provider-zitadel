# The documents of the project's .zitadel/ directory, as the zitadel CLI
# deploys them. Any document can also be written with jsonencode().
resource "zitadel_release" "shop" {
  schemas          = [file("${path.module}/.zitadel/schemas/human-user.json")]
  flow_definitions = [file("${path.module}/.zitadel/flows/default-login.json")]

  idps = [jsonencode({
    slug         = "google"
    protocol     = "oidc"
    display_name = "Google"
    oidc = {
      issuer = "https://accounts.google.com"
      # A Terraform string writes the ${{ NAME }} variable reference as $${{ NAME }}.
      client_id     = "$${{ GOOGLE_CLIENT_ID }}"
      client_secret = "$${{ GOOGLE_CLIENT_SECRET }}"
      scopes        = ["openid", "profile", "email"]
    }
  })]

  oauth   = jsonencode({ enabled = true })
  message = "Sign in with Google"
}
