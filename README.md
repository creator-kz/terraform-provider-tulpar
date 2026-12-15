# Terraform/OpenTofu provider for Tulpar VE

The provider `creator-kz/tulpar` describes a site of [Tulpar VE](https://github.com/creator-kz) as code: VMs and
containers, SDN, the firewall, HA, availability groups, DRS, node networks, images in storages, pools, folders, tags,
the fabric IPAM, roles, bindings, API applications, event subscriptions, from 0.2.0 the site's own backup, from
0.3.0 VDI, from 0.4.0 the DevOps kit's Kubernetes cluster and ingress, data services, SAN and node tuning and from
0.5.0 configuration management: Ansible's definitions, Jenkins' pipelines and credentials, Puppet's classification,
environments and autosigning, from 0.6.0 server provisioning — the servers' BMCs and the servers approved into the
seed as nodes — with the network fabric and the controllers to read, and from 0.7.0 the rest of the site's settings:
the sections of the console's settings, on-call duty, GSM, the licence keys, the source of updates and the AI
assistant's key, from 0.8.0 EVI's backup jobs, the AI on duty's settings and a guest by its number, and in 1.0.0 —
the first stable release — every declarative object of the site (the last to come: a container's adapters after the
first and its mount points), from 1.1.0 the CI/CD settings of the Kubernetes cluster and who holds its Ingress address, from 1.2.0 delivery through Argo CD (its settings and delivery projects). It works with OpenTofu ≥ 1.6 and Terraform ≥ 1.5 (plugin protocol 6) and talks only to
Tulpar's integration API (`/api/v1`, port 8444 of the console's address) as an application of Tulpar.

```hcl
terraform {
  required_providers {
    tulpar = {
      source  = "creator-kz/tulpar"
      version = "~> 1.0"
    }
  }
}

provider "tulpar" {
  endpoint = "https://console.example:8444" # or TULPAR_API
  app      = "terraform"                    # or TULPAR_APP
  # secret: TULPAR_SECRET; the site's CA: ca_file or TULPAR_CA
}
```

The documents of the provider are in [docs/](docs/) — every resource and data source with its example and import,
and the guides: [getting started](docs/guides/getting-started.md), [closed sites](docs/guides/closed-sites.md) (the
provider from Tulpar's mirror) and [compatibility](docs/guides/compatibility.md). [examples/complete](examples/complete)
is a small project on a site — a pool, a folder and a tag, an SDN network, a firewall group, two web VMs kept apart by
DRS and under HA, a cache in a container, with `backup = true` a nightly copy of its backups to USB disks — which the
acceptance tests apply, plan again without changes and destroy.
The IaC guide of Tulpar (installation from a registry or from the mirror of a closed site, roles by task, state,
environments, import of an existing site, pipelines, secrets) ships with Tulpar in three languages (`IAC.md`).

## Compatibility

| Provider | Tulpar VE | What it needs of the API |
|---|---|---|
| 0.1.x | 1.31.0 or later | the capabilities `bindings.ids`, `firewall.rules.replace`, `pools`, `folders`, `tags`, `vms.cloudinit`, `objects.etag`; `ipam` (the site licence's function) for the IPAM resources |
| 0.2.x | 1.32.0 or later | the same; `backup` (the site licence's function) for the backup resources and data sources |
| 0.3.x | 1.33.0 or later | the same; `vdi` (the site licence's function) for the VDI resources and data sources |
| 0.4.x | 1.34.0 or later | the same; `k8s`, `services`, `san`, `tuning` (the site licence's functions) for the Kubernetes, data services, SAN and tuning resources and data sources |
| 0.5.x | 1.35.0 or later | the same; `cm` (the site licence's function) for the Ansible, Jenkins and Puppet resources and data sources |
| 0.6.x | 1.36.0 or later | the same; `provision` and `fabric` (the site licence's functions) for the provisioning resources and data sources and the fabric's data source; `controllers` (the commercial edition) for the controllers' data source |
| 0.7.x | 1.37.0 or later | the same; `settings`, `licence.keys` for the settings and the licence keys; `oncall`, `gsm`, `updates`, `ai` (the site licence's functions) for on-call duty, GSM, the source of updates and the language model's key |
| 0.8.x | 1.38.0 or later | the same; `guests.reads` for the guest's data source; `evi.backup` (the site licence's function backup) for EVI's backup jobs; `ai` for the AI on duty's settings |
| 1.0.x | 1.38.0 or later (released with 1.39.0) | the same; a container's adapters after the first and its mount points need nothing new |

## Development

```bash
make build                 # go build
make test                  # unit tests (a fake API on httptest)
make lint                  # go vet and staticcheck
make docs                  # documents from the schemas, examples and templates (tfplugindocs)
make docs-check            # the documents are what make docs makes (CI)
TF_ACC=1 make testacc      # acceptance tests against the Tulpar API named by TULPAR_API/APP/SECRET/CA
```

Acceptance tests need a Tulpar API: Tulpar's `tests/iac/fake_site.py` serves the real API over a fake EVI on
127.0.0.1 and writes the variables to `env.sh`; Tulpar's lab runs the same tests against pve-sim.

## Releases

A tag `vX.Y.Z` builds the release (`.goreleaser.yml`): the archives for Linux, Windows, macOS and FreeBSD, their
`SHA256SUMS` signed with the release key (the repository's secrets `GPG_PRIVATE_KEY` and `PASSPHRASE`) and the registry
manifest. The OpenTofu and Terraform registries take the release from GitHub; [CHANGELOG.md](CHANGELOG.md) says what
each release brings.

## Licence

MPL-2.0 — see [LICENSE](LICENSE).
