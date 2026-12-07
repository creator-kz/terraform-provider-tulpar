# The DevOps kit's Kubernetes cluster: three control planes (etcd's quorum) and four workers, Harbor with it.
resource "tulpar_k8s_cluster" "devops" {
  control_planes = 3
  workers        = 4
  worker_size = {
    cores     = 8
    memory_mb = 16384
    disk_gb   = 120
  }
  cilium_tunnel = "geneve"
  harbor        = true
  # destroy_mode = "purge"   # destroying it would delete the VMs and their data too
}
