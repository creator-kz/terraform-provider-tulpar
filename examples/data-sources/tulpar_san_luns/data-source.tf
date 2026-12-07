# The LUNs of c1 nobody uses yet: what a tulpar_san_lun can take.
data "tulpar_san_luns" "free" {
  cluster = "c1"
  free    = true
}

output "free_luns" {
  value = [for l in data.tulpar_san_luns.free.luns : "${l.wwid} (${l.vendor} ${l.product}, ${l.size_bytes} bytes)"]
}
