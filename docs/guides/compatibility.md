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

The provider reads the API's capabilities (`GET /api/v1/`) when it starts and at each plan of a resource: a resource
whose capability the site lacks fails at plan with what it needs — «the Tulpar API at … (version …) lacks …: it needs
Tulpar 1.31.0 or later» — before anything changes.

OpenTofu 1.6 or later and Terraform 1.5 or later (plugin protocol 6). The provider's own releases follow semantic
versioning: within 0.x a minor release may change a resource; from 1.0.0 on only a major release does.
