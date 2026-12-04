terraform {
  required_providers {
    zitadel = {
      source  = "zitadel/zitadel"
      version = "~> 4.0"
    }
  }
}

# The url, token and project_id can also be set with ZITADEL_URL,
# ZITADEL_TOKEN and ZITADEL_PROJECT_ID.
provider "zitadel" {
  url        = "https://acc.nextgen.zitadel.com"
  token      = var.zitadel_token # a project secret or a personal access token
  project_id = "proj_01JX2QE1K0YJKP0JTN428A6DPB"
}

variable "zitadel_token" {
  type      = string
  sensitive = true
}
