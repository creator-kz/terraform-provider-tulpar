# A small shop on Tulpar VE: its own pool, folder and tag; its network (an SDN VLAN zone, a VNet and a subnet); two
# web VMs from a cloud image set up by cloud-init, kept on different nodes by DRS where the cluster has them, the first
# under HA; a cache in a container; the web servers' firewall as a security group; with var.backup, its backups copied
# off the node every night; with var.vdi, desktops for its staff cloned from a template; with var.cm, Ansible's
# baseline of its VMs every night.

locals {
  gateway = cidrhost(var.network, 1)
  prefix  = split("/", var.network)[1]
}

resource "tulpar_tag" "shop" {
  name  = "shop"
  color = "#27ae60"
}

resource "tulpar_folder" "shop" {
  name = "Shop"
}

resource "tulpar_pool" "shop" {
  cluster  = var.cluster
  name     = "shop"
  title    = "The shop"
  priority = "normal"
  quota = {
    vcpus      = 16
    memory_gib = 32
    guests     = 10
  }
}

# The network

resource "tulpar_sdn_zone" "shop" {
  cluster = var.cluster
  zone    = "shop"
  type    = "vlan"
  bridge  = var.uplink
}

resource "tulpar_sdn_vnet" "shop" {
  cluster = var.cluster
  vnet    = "shopnet"
  zone    = tulpar_sdn_zone.shop.zone
  tag     = var.vlan
  alias   = "The shop"
}

resource "tulpar_sdn_subnet" "shop" {
  cluster = var.cluster
  vnet    = tulpar_sdn_vnet.shop.vnet
  cidr    = var.network
  gateway = local.gateway
  snat    = true
}

# The web servers' firewall

resource "tulpar_firewall_security_group" "web" {
  cluster = var.cluster
  name    = "shopweb"
  comment = "The shop's web servers"
}

resource "tulpar_firewall_rules" "web_group" {
  scope   = "group"
  cluster = var.cluster
  group   = tulpar_firewall_security_group.web.name
  rule = [
    { type = "in", action = "ACCEPT", proto = "tcp", dport = "80,443", comment = "HTTP and HTTPS" },
    { type = "in", action = "ACCEPT", proto = "tcp", dport = "22", source = var.network, comment = "SSH from the shop" },
  ]
}

# The web VMs

resource "tulpar_vm" "web" {
  count     = 2
  cluster   = var.cluster
  node      = var.node
  name      = "shop-web-${count.index + 1}"
  cores     = 2
  memory    = 2048
  pool      = tulpar_pool.shop.name
  folder_id = tonumber(tulpar_folder.shop.id)
  tags      = [tulpar_tag.shop.name, "web"]

  source  = { image = { volid = var.image, storage = var.storage } }
  disk    = [{ interface = "scsi0", size_gib = 20 }]
  network = [{ bridge = tulpar_sdn_vnet.shop.vnet, firewall = true }]
  cloud_init = {
    user     = "ops"
    ssh_keys = [var.ssh_key]
    ip       = [{ address = "${cidrhost(var.network, 11 + count.index)}/${local.prefix}", gateway = local.gateway }]
  }

  started    = var.start
  depends_on = [tulpar_sdn_subnet.shop]
}

resource "tulpar_firewall_rules" "web" {
  count   = 2
  scope   = "vm"
  cluster = var.cluster
  vmid    = tulpar_vm.web[count.index].vmid
  rule = [
    { type = "group", group = tulpar_firewall_security_group.web.name },
  ]
}

resource "tulpar_drs_rule" "web_apart" {
  cluster = var.cluster
  name    = "shop-web-apart"
  type    = "apart"
  guests  = tulpar_vm.web[*].vmid
  policy  = "should" # where the cluster has the nodes; "must" refuses a cluster smaller than the rule
}

resource "tulpar_ha" "web" {
  cluster     = var.cluster
  vmid        = tulpar_vm.web[0].vmid
  state       = var.start ? "started" : "stopped" # HA keeps the VM as the guests are meant to be
  max_restart = 2
}

# The cache

resource "tulpar_container" "cache" {
  cluster    = var.cluster
  node       = var.node
  name       = "shop-cache"
  ostemplate = var.container_template
  storage    = var.storage
  size_gib   = 8
  memory     = 1024
  pool       = tulpar_pool.shop.name
  tags       = [tulpar_tag.shop.name]
  ssh_keys   = [var.ssh_key]

  network = {
    bridge = tulpar_sdn_vnet.shop.vnet
    ip     = "${cidrhost(var.network, 20)}/${local.prefix}"
    gw     = local.gateway
  }

  started    = var.start
  depends_on = [tulpar_sdn_subnet.shop]
}

# The shop's backups (var.backup): EVI's jobs write them to a directory of the node; a policy copies the newest of each
# shop guest every night to a set of USB disks plugged into the node and keeps a week of them.

resource "tulpar_backup_repository" "shop" {
  count = var.backup ? 1 : 0
  name  = "shop-bk"
  type  = "dir"
  node  = var.node
  path  = "/srv/backup/shop"
}

resource "tulpar_backup_target" "shop" {
  count = var.backup ? 1 : 0
  name  = "shop-usb"
  type  = "usb"
  node  = var.node
}

resource "tulpar_backup_policy" "shop" {
  count    = var.backup ? 1 : 0
  name     = "shop-nightly"
  from     = [tulpar_backup_repository.shop[0].name]
  to       = tulpar_backup_target.shop[0].name
  guests   = { tags = [tulpar_tag.shop.name] }
  schedule = "daily"
  keep     = { daily = 7 }
}

# The staff's desktops (var.vdi): linked clones of the desktop template, any free one to a user of the group, made anew
# after they leave; three kept ready.

resource "tulpar_vdi_pool" "shop" {
  count     = var.vdi ? 1 : 0
  name      = "shop-desks"
  title     = "Shop desktops"
  cluster   = var.cluster
  type      = "automated"
  template  = var.desktop_template
  protocols = ["spice", "html5"]
  max       = 10
  min       = 3
  spare     = 3
}

resource "tulpar_vdi_entitlement" "shop" {
  count    = var.vdi ? 1 : 0
  to       = "pool:${tulpar_vdi_pool.shop[0].name}"
  subjects = var.desktop_users
}

# The shop's baseline (var.cm): Ansible's inventory of the shop's VMs (by its tag), a project kept in the console with
# its playbook, a template that runs it with an SSH key the console makes and a schedule running it every night.

resource "tulpar_ansible_credential" "shop" {
  count        = var.cm ? 1 : 0
  name         = "shop-deploy"
  kind         = "ssh"
  user         = "deploy"
  generate_key = true
}

resource "tulpar_ansible_inventory" "shop" {
  count       = var.cm ? 1 : 0
  name        = "shop"
  description = "the shop's VMs"
  cluster_vms = true
  vm_tags     = [tulpar_tag.shop.name]
}

resource "tulpar_ansible_project" "shop" {
  count = var.cm ? 1 : 0
  name  = "shop"
  files = {
    "site.yml" = <<-YAML
      - name: Shop baseline
        hosts: all
        become: true
        tasks:
          - name: Chrony keeps the time
            ansible.builtin.package:
              name: chrony
              state: present
    YAML
  }
}

resource "tulpar_ansible_template" "shop" {
  count       = var.cm ? 1 : 0
  name        = "shop-baseline"
  project     = tulpar_ansible_project.shop[0].name
  inventory   = tulpar_ansible_inventory.shop[0].name
  playbook    = "site.yml"
  credentials = [tulpar_ansible_credential.shop[0].name]
  become      = true
}

resource "tulpar_ansible_schedule" "shop" {
  count    = var.cm ? 1 : 0
  name     = "shop-nightly"
  template = tulpar_ansible_template.shop[0].name
  cron     = "0 2 * * *"
}
