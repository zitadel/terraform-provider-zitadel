# Build

The provider uses the Zitadel nextgen Go client, `go.zitadel.com/zitadel/v5`. It is not published yet, so `go.mod`
replaces it with a checkout of [zitadel/nextgen](https://github.com/zitadel/nextgen) next to this repository:

```bash
git clone https://github.com/zitadel/nextgen ../nextgen
go build ./...
```

# Debug

1. Run the local plugin code with your debugging IDE of choice with something similar to `go run . -debug`.
2. Set breakpoints in your IDE.
3. In your shell, apply the resource you are working on.
   ```bash
   # export the printed environment variable from the go run . -debug command above. E.g.
   export TF_REATTACH_PROVIDERS='{"registry.terraform.io/zitadel/zitadel":{"Protocol":"grpc","ProtocolVersion":6,"Pid":8123,"Test":true,"Addr":{"Network":"unix","String":"/tmp/plugin275634719"}}}'
   # go to a directory containing .tf files.
   cd /my-zitadel-terraform-files
   # apply them
   terraform apply
   ```
4. The execution stops at your breakpoints.

# Run Acceptance Tests

The acceptance tests run against a Zitadel nextgen server. Each test creates a project of its own without a
credential, so the server needs no setup. Start one from the nextgen checkout, which keeps its SQLite database beside
the binary:

```bash
(cd ../nextgen/apps/api && go build -o /tmp/nextgen/nextgen .)
(cd /tmp/nextgen && ./nextgen --migrate)
```

Then run the tests against it:

```bash
TF_ACC=1 ZITADEL_URL=http://localhost:8080 go test -p 1 ./...
```

Without `TF_ACC`, only the unit tests run. One of them, `TestAPICoverage`, reads the API's spec from the nextgen
checkout (or from `ZITADEL_OPENAPI_SPEC`) and fails when an operation the provider calls gains or loses a request
field. Say in `apiCoverage` whether the provider sends the field, passes it through as JSON, or skips it, and why.

`TF_ACC_TERRAFORM_PATH` selects the Terraform binary. OpenTofu works too: set it to the `tofu` binary and set
`TF_ACC_PROVIDER_HOST=registry.opentofu.org`.

# Ensure the code is formatted correctly

```bash
# Format go code
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run --fix
# Format Terraform example files
terraform fmt -recursive
```

# Generate Docs

1. Maintain `templates/index.md.tmpl` and the files in `examples/` by hand. The resource and data source pages come
   from the schema descriptions and the examples.
2. Generate the docs:
   ```bash
   go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs@v0.24.0 generate --provider-name zitadel --rendered-provider-name Zitadel
   ```
