# Terraform Provider for Closient

Manage a Closient product-identity catalog — organizations, brands, and products — as infrastructure as code.

An SDK is a convenience for someone who is already integrated. A Terraform provider puts product identity into the
customer's own IaC repo and CI pipeline: their product catalog becomes version-controlled, reviewed, and deployed
alongside the rest of their infrastructure.

The provider is published on the Terraform Registry as
[`closient/closient`](https://registry.terraform.io/providers/closient/closient/latest). This repository is a release
mirror: it is exported from the Closient source tree for each release, so pull requests here are not merged; report problems to
[support@closient.com](mailto:support@closient.com).
Releases are built by GoReleaser and signed; the Registry checks the signature on `terraform init`.

## What is in the provider

### What is implemented

| Terraform type | Kind | API surface | Import |
|---|---|---|---|
| `closient_organization` | Resource | `/account/api/v1/organizations` | by ID |
| `closient_brand` | Resource | `/brands/api/v1/brands` | `<organization_id>/<brand_id>` |
| `closient_product` | Resource | `/products/api/v1/products` | by GTIN |
| `closient_product_lot` | Resource | lot templates | by ID |
| `closient_product_link` | Resource | resolution rules | by ID |
| `closient_organization` | Data source | ID or name lookup | — |
| `closient_brand` | Data source | ID, or name within an organization | — |
| `closient_product` | Data source | GTIN lookup | — |

### What is deliberately not implemented

Organization membership (inviting people, changing roles, removing members) has no resource. The API allows those
acts only to a signed-in person, never to an API key, so a provider authenticating with a key cannot perform them.

### API keys act on their own organization only

Every request acts on the organization the provider's API key belongs to; any other organization answers 404. Two
consequences:

- `closient_organization` creates a *new* organization and keeps its founding key in the sensitive `api_key`
  attribute. The provider's own key cannot see that organization, so manage its brands and products from a
  configuration whose provider uses the founding key. Store state securely: it holds that key.
- Importing `closient_organization` works only for the provider key's own organization, and its `api_key` stays null.

## Usage

```hcl
terraform {
  required_providers {
    closient = {
      source  = "closient/closient"
      version = "~> 0.1"
    }
  }
}

provider "closient" {
  # Reads CLOSIENT_API_KEY when omitted.
}

# The organization the API key belongs to.
data "closient_organization" "own" {
  name = "Fernhollow Pantry (Demo)"
}

resource "closient_brand" "organics" {
  organization_id = data.closient_organization.own.id
  name            = "Fernhollow Organics (Demo)"
  website         = "https://organics.fernhollow.example"
}

resource "closient_product" "oats" {
  gtin            = "09520000123451"
  organization_id = data.closient_organization.own.id
  product_name    = "Organic Rolled Oats"
  brand           = closient_brand.organics.name
  net_content     = "340g"
}
```

### Configuration

| Argument | Environment variable | Default |
|---|---|---|
| `api_key` | `CLOSIENT_API_KEY` | — (required) |
| `base_url` | `CLOSIENT_BASE_URL` | `https://www.closient.com` |

API keys are created under Organization settings → API keys, or through
`POST /account/api/v1/organizations/{organization_id}/api-keys`. They are sent as the `X-API-Key` header.

## Two behaviours worth knowing before you apply

**`terraform destroy` on a product unclaims it; it does not delete it.** The Closient catalog is shared and
crowd-sourced, so a GTIN record can predate your organization and be referenced by scans and open-data imports.
`DELETE /products/api/v1/products/{gtin}` is documented as "unclaim and deactivate": your claim is released, the brand
link is cleared and the resolver is disabled, but the catalog row survives. The resource treats an unclaimed GTIN as
absent, so refresh-after-destroy behaves the way Terraform expects.

**Creating a product that already exists claims it instead.** The API returns 409 for a GTIN already in the catalog and
documents `POST /products/{gtin}/claim` as the correct next call. The resource follows that path automatically, so
adopting the provider against an existing catalog does not require importing every product first.

## Deprecation warnings

The Closient API marks deprecated operations with `Deprecation`, `Sunset` and `Link` response headers (RFC 9745,
RFC 8594, RFC 8288). The provider reads them on every response and shows a warning in `terraform plan` and
`terraform apply` naming the endpoint, its sunset date, the successor and the migration guide. Each endpoint warns once
per run, and the warning turns loud ("SUNSET IN N DAYS") within 30 days of the sunset. The same text is logged at WARN
level (set `TF_LOG=WARN` to see it in the provider log).

Once an endpoint is retired (HTTP 410 with deprecation headers) the provider returns an
error that names the retirement date, the replacement and the migration guide; upgrade the provider to the latest
release. A response whose `Sunset` date has passed but which was still served (so the change may have applied) produces a
"SUNSET PASSED" warning, never an error. A server reporting a newer API major version than the provider supports produces a one-time warning too.

Set `CLOSIENT_QUIET_DEPRECATIONS=1` to silence the warnings. It never hides the retirement error.

## Local development

Requires Go (see the `go` directive in `go.mod` for the minimum) and Terraform.

```bash
make build      # compile the plugin binary
make test       # unit tests — no credentials, no network
make lint       # gofmt check + go vet
make docs       # regenerate docs/ with tfplugindocs
make install    # build into GOBIN for the dev_overrides below
```

`make install` writes the binary into the local filesystem mirror. Point Terraform at it with a `dev_overrides` block
in `~/.terraformrc`:

```hcl
provider_installation {
  dev_overrides {
    "closient/closient" = "/home/you/go/bin"
  }
  direct {}
}
```

### Acceptance tests

The acceptance suite drives a real `terraform` binary against a real Closient deployment, creating and destroying live
records. It is gated on `TF_ACC` and **skips entirely** without it.

Closient runs it against its testing deployment on every change to the provider, each time with a throwaway
organization, a fresh manager key and a 952-prefix (GS1 demonstration) GTIN, and tombstones the organization
afterwards. To run it by hand against a non-production deployment:

```bash
export TF_ACC=1
export CLOSIENT_API_KEY='csb_...'                # a manager key of the organization below
export CLOSIENT_BASE_URL='https://...'           # a non-production deployment
export CLOSIENT_TEST_ORGANIZATION_ID='...'       # a disposable organization there
export CLOSIENT_TEST_GTIN='0952...'              # a GS1 demonstration GTIN-14
make testacc
```

Never run these against production: they would create real brands and claim real GTINs
in the shared catalog.

## Repository layout

```
main.go                      plugin entrypoint; declares the registry address
internal/client/             hand-written HTTP client for the endpoints the provider needs
internal/provider/           provider, resources, data sources
docs/                        generated by tfplugindocs — do not hand-edit
examples/                    the source of the "Example Usage" blocks in docs/
```

`docs/` is generated from the schema plus `examples/`. Edit the schema descriptions or the examples and run
`make docs`; hand edits to `docs/` are overwritten.
