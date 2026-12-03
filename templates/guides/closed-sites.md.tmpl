---
page_title: "Closed sites: the provider from Tulpar's mirror"
subcategory: ""
description: |-
  Installing the provider without access to a public registry: the console's network mirror and the files of the ISO.
---

# Closed sites: the provider from Tulpar's mirror

A site without access to the public registries installs the provider from Tulpar itself. The delivery of each Tulpar
release carries the provider's release it was tested with, for Linux, Windows and macOS (amd64 and arm64):

* the console serves it as a network mirror at `https://<controller>:8443/iac/providers/` — read-only, without a
  sign-in;
* the ISO carries the same files in `/usr/share/tulpar/iac/providers/` for a filesystem mirror.

## The network mirror

The CLI configuration of the machine that runs OpenTofu or Terraform (`~/.tofurc`, `~/.terraformrc` or the file named
by `TF_CLI_CONFIG_FILE`):

```hcl
provider_installation {
  network_mirror {
    url     = "https://console.example:8443/iac/providers/"
    include = ["registry.opentofu.org/creator-kz/tulpar", "registry.terraform.io/creator-kz/tulpar"]
  }
  direct {
    exclude = ["registry.opentofu.org/creator-kz/tulpar", "registry.terraform.io/creator-kz/tulpar"]
  }
}
```

The console's certificate must be trusted by the machine (the site's CA in its system store, or `SSL_CERT_FILE`).

## A filesystem mirror

Copy `/usr/share/tulpar/iac/providers/` from the ISO to the machine, then:

```hcl
provider_installation {
  filesystem_mirror {
    path    = "/opt/tulpar/iac/providers"
    include = ["registry.opentofu.org/creator-kz/tulpar", "registry.terraform.io/creator-kz/tulpar"]
  }
}
```

A filesystem mirror gives no sums of the other platforms' archives: `tofu init` warns of an incomplete lock file, and
`tofu providers lock` through the network mirror adds them. `tofu init` checks the provider's archives against the
hashes the mirror lists; commit `.terraform.lock.hcl` so that every pipeline installs the same build.
