---
page_title: "Getting started"
subcategory: ""
description: |-
  An application of Tulpar for Terraform, the provider's settings, a first VM and the import of an existing site.
---

# Getting started

## 1. An application and its rights

In the console, Security → API applications, create an application (`terraform`) and bind a role to it at the scopes
it will manage — a resource pool, a cluster, the whole site. Copy its secret: the console shows it once. Allow the
application only from the addresses of the machines that run Terraform.

## 2. The provider

```terraform
terraform {
  required_providers {
    tulpar = {
      source  = "creator-kz/tulpar"
      version = "~> 1.0"
    }
  }
}

# The endpoint, the application and its secret may come from TULPAR_API, TULPAR_APP and TULPAR_SECRET; the site's
# CA from TULPAR_CA.
provider "tulpar" {
  endpoint = "https://console.example:8444"
  app      = "terraform"
  ca_file  = "tulpar-ca.pem"
}
```

Give the secret through the environment, not the configuration:

```shell
export TULPAR_API=https://console.example:8444
export TULPAR_APP=terraform
export TULPAR_SECRET=...        # from a vault, never from the repository
export TULPAR_CA=tulpar-ca.pem
```

## 3. A first VM

```terraform
# A VM from a cloud image, set up by cloud-init.
resource "tulpar_vm" "web" {
  cluster = "c1"
  node    = "evi01"
  name    = "web1"
  cores   = 2
  memory  = 4096
  pool    = "prod/web"
  tags    = ["web"]

  source = {
    image = {
      volid   = "local:import/noble-server-cloudimg-amd64.qcow2"
      storage = "ceph-vm"
    }
  }
  disk = [
    { interface = "scsi0", size_gib = 32 },
    { interface = "scsi1", size_gib = 100, storage = "ceph-vm" },
  ]
  network = [
    { bridge = "vmbr0", firewall = true },
  ]
  cloud_init = {
    user     = "ops"
    ssh_keys = [file("~/.ssh/id_ed25519.pub")]
    ip       = [{ address = "10.20.0.31/24", gateway = "10.20.0.1" }]
  }
}

# A VM cloned from a template.
resource "tulpar_vm" "app" {
  cluster = "c1"
  name    = "app1"
  source = {
    clone = {
      vmid = 9000
      full = true
    }
  }
}
```

`tofu plan` (or `terraform plan`) shows what will be made; `apply` makes it and waits for its tasks.

## 4. What is already on the site

Every resource can be imported by its id: the import of an existing pool, VM or rule list, then a plan, shows no
changes when the configuration says what the site has.

```shell
# The import id is the resource's id:
terraform import tulpar_vm.web c1/101
```

## 5. The state

The state holds the secrets of applications and subscriptions and the cloud-init passwords of VMs. Keep it encrypted:
OpenTofu's state encryption, or a backend that encrypts it and limits who reads it.
