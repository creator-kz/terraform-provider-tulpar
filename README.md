# Terraform/OpenTofu provider for Tulpar VE

The provider `creator-kz/tulpar` describes a site of [Tulpar VE](https://github.com/creator-kz) as code: VMs and
containers, SDN, the firewall, HA, availability groups, DRS, node networks, images in storages, pools, folders, tags,
the fabric IPAM, roles, bindings, API applications and event subscriptions. It works with OpenTofu ≥ 1.6 and
Terraform ≥ 1.5 (plugin protocol 6) and talks only to Tulpar's integration API (`/api/v1`, port 8444 of the console's
address) as an application of Tulpar.

```hcl
terraform {
  required_providers {
    tulpar = {
      source  = "creator-kz/tulpar"
      version = "~> 0.1"
    }
  }
}

provider "tulpar" {
  endpoint = "https://console.example:8444" # or TULPAR_API
  app      = "terraform"                    # or TULPAR_APP
  # secret: TULPAR_SECRET; the site's CA: ca_file or TULPAR_CA
}
```

The documents of the provider are in [docs/](docs/); the IaC guide of Tulpar (installation from a registry or from
the mirror of a closed site, roles by task, state, pipelines, import of an existing site) ships with Tulpar in three
languages (`IAC.md`).

## Compatibility

| Provider | Tulpar VE | What it needs of the API |
|---|---|---|
| 0.1.x | 1.31.0 or later | the capabilities `bindings.ids`, `firewall.rules.replace`, `pools`, `folders`, `tags`, `vms.cloudinit`, `objects.etag`; `ipam` (the site licence's function) for the IPAM resources |

## Development

```bash
make build                 # go build
make test                  # unit tests (a fake API on httptest)
make lint                  # go vet and staticcheck
make docs                  # documents from the schemas and examples (tfplugindocs)
TF_ACC=1 make testacc      # acceptance tests against the Tulpar API named by TULPAR_API/APP/SECRET/CA
```

Acceptance tests need a Tulpar API: Tulpar's `tests/iac/fake_site.py` serves the real API over a fake EVI on
127.0.0.1 and writes the variables to `env.sh`; Tulpar's lab runs the same tests against pve-sim.

## Licence

MPL-2.0 — see [LICENSE](LICENSE).
