---
page_title: "Compatibility"
subcategory: ""
description: |-
  Which releases of Tulpar VE each release of the provider works with, and what it needs of the API.
---

# Compatibility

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
| 1.1.x | 1.38.0 or later | the same; `k8s.ci` (Tulpar 1.58.0, the site licence's function k8s) for `tulpar_k8s_ci`; `tulpar_k8s_ingress`'s `address` — Tulpar 1.57.0 or later |
| 1.2.x | 1.38.0 or later | the same; `k8s.delivery` (Tulpar 1.59.0, the site licence's function k8s) for `tulpar_k8s_delivery` and `tulpar_k8s_delivery_project` |

The provider reads the API's capabilities (`GET /api/v1/`) when it starts and at each plan of a resource: a resource
whose capability the site lacks fails at plan with what it needs — «the Tulpar API at … (version …) lacks …: it needs
Tulpar 1.32.0 or later and the site licence's function backup» — before anything changes.

OpenTofu 1.6 or later and Terraform 1.5 or later (plugin protocol 6); the write-only secrets — the backup
resources' (`secret_key_wo`, `password_wo`), a basic-auth middleware's users (`users_wo`), an iSCSI target's CHAP
password (`chap_password_wo`), the Ansible and Jenkins credentials' (`secret_wo`), a BMC's password (`password_wo`),
the settings' write-only keys (`secrets_wo`), the PBX's password (`sip_password_wo`), GSM's secrets (`sim_pin_wo`,
`smpp_password_wo`, `provider_key_wo`), the proxy's password of the updates (`proxy_password_wo`) — need Terraform 1.11
or OpenTofu 1.11; with older ones they are set in the console. `tulpar_licence_key` and `tulpar_ai_llm_key` are made of
their secret (`text_wo`, `api_key_wo`): they need Terraform 1.11 or OpenTofu 1.11. The provider's own releases follow semantic
versioning: within 0.x a minor release could change a resource; from 1.0.0 on only a major release does — a minor
release adds, a patch release fixes.
