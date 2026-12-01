# Terraform Provider ImageFactory

Run the following command to build the provider

```shell
go build -o terraform-provider-imagefactory
```

## Test sample configuration

First, build and install the provider.

```shell
make install
```

Then, run the following command to initialize the workspace and apply the sample configuration.

```shell
terraform init && terraform apply
```

## Upgrading `imagefactory_variable` IDs

`imagefactory_variable.id` is now the variable name within the customer selected
by the provider credentials, not a fingerprint of its value. A refresh under
that same customer migrates existing resources using their saved `name`; the
ID change alone does not replace the variable.

With the new provider selected, review `terraform plan -refresh-only` and, once
verified, use `terraform apply -refresh-only` to record the migration. Then review
a regular `terraform plan`: outputs referencing `.id` change, and dependent
resources can be updated or replaced. Use `.name` where you mean the variable
name.

If `name` is missing from state, verify the variable in the correct customer
before re-importing by name; there is no lookup or import by legacy fingerprint.
The API does not return the value, so keep it in your Terraform configuration.
Historical state versions are not rewritten; consult the owners about any
needed rotation.

## Install the released provider

1. Download the Terraform provider zip package from the Github releases that is right for your OS.
2. Unzip package
3. Run `./install.sh`
