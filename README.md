# Zitadel Terraform Provider

## A Better Identity and Access Management Solution

Identity infrastructure, simplified for you.

Learn more about ZITADEL by checking out the [source repository on GitHub](https://github.com/zitadel/zitadel)

## About this Terraform Provider

This is the official Zitadel Terraform provider for the **next generation of Zitadel**. It manages projects, the
configuration releases and deployments they serve, and their users, teams, grants and variables.

> **Preview:** version 4 is a rewrite for Zitadel nextgen, whose API is still in preview. It does not work with
> Zitadel v4 or earlier; use version 3 of the provider, `~> 3.0`, for those.

| Resource | What it manages |
| --- | --- |
| `zitadel_project` | A project: the boundary of a product's users, sessions and configuration |
| `zitadel_project_origin` | An origin pattern the project accepts requests from |
| `zitadel_variable` | A project variable or secret, referenced by documents as `${{ NAME }}` |
| `zitadel_release` | An immutable release built from the `.zitadel/` documents: schemas, flows, IdPs, applications, policies, branding, OAuth settings |
| `zitadel_deployment` | Makes a release live on the project's primary origins or on preview URLs |
| `zitadel_user` | A user, whose attributes satisfy a user schema |
| `zitadel_team`, `zitadel_team_membership` | Teams, such as customers, and their members |
| `zitadel_grant` | A user's or team's `viewer`, `editor` or `admin` role on a project |

Data sources: `zitadel_project`, `zitadel_user` (by ID or identifier) and `zitadel_team` (by ID or name).

See [`docs/`](docs/index.md) for the reference and [`examples/`](examples) for examples.

## Contributing

If you find a bug or want to request a new feature, please open
an [issue](https://github.com/zitadel/terraform-provider-zitadel/issues).
Contributions to the provider are very welcome, please follow the general guidance in
the [Contribution Guide](https://github.com/zitadel/terraform-provider-zitadel/blob/main/CONTRIBUTING.md).

## Contributors

<a href="https://github.com/zitadel/terraform-provider-zitadel/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=zitadel/terraform-provider-zitadel" />
</a>
