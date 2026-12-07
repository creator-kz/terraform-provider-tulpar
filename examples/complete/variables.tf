variable "cluster" {
  type        = string
  description = "The cluster the shop runs in."
}

variable "node" {
  type        = string
  description = "The node its guests are made on (DRS may move them later)."
}

variable "storage" {
  type        = string
  description = "The storage of the guests' disks (shared: the VMs can move)."
}

variable "image" {
  type        = string
  description = "A cloud image the VMs are made from: its volid, local:import/noble-server-cloudimg-amd64.qcow2."
}

variable "container_template" {
  type        = string
  description = "The container's template: local:vztmpl/debian-13-standard_13.1-1_amd64.tar.zst."
}

variable "ssh_key" {
  type        = string
  description = "The operators' SSH public key."
}

variable "network" {
  type        = string
  description = "The shop's subnet; its first address is the gateway."
  default     = "10.77.0.0/24"
}

variable "uplink" {
  type        = string
  description = "The nodes' bridge the shop's VLAN zone is on."
  default     = "vmbr0"
}

variable "vlan" {
  type        = number
  description = "The shop network's VLAN."
  default     = 377
}

variable "start" {
  type        = bool
  description = "Run the guests once made (false: made and left stopped)."
  default     = true
}

variable "backup" {
  type        = bool
  description = "Copy the shop's backups off its node (Tulpar 1.32+, the site licence's function backup, the component «Backup» on)."
  default     = false
}

variable "vdi" {
  type        = bool
  description = "Desktops for the shop's staff (Tulpar 1.33+, the site licence's function vdi, VDI on at the site)."
  default     = false
}

variable "cm" {
  type        = bool
  description = "Ansible's nightly baseline of the shop's VMs (Tulpar 1.35+, the site licence's function cm, a service «Ansible»)."
  default     = false
}

variable "desktop_template" {
  type        = number
  description = "With var.vdi: the VMID of the desktops' template (a VM template of the cluster)."
  default     = null
}

variable "desktop_users" {
  type        = list(string)
  description = "With var.vdi: who may take the desktops — user:<login>@<directory>, group:<group>@<directory>."
  default     = ["group:shop@evi"]
}
