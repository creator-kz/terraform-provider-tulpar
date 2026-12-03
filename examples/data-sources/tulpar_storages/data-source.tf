data "tulpar_storages" "evi01" {
  cluster = "c1"
  node    = "evi01"
}

output "free_gib" {
  value = { for s in data.tulpar_storages.evi01.storages : s.storage => floor((s.total - s.used) / 1073741824) }
}
