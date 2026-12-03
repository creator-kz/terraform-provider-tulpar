data "tulpar_storage_content" "images" {
  cluster = "c1"
  node    = "evi01"
  storage = "local"
  content = "import"
}

output "images" {
  value = [for f in data.tulpar_storage_content.images.files : f.volid]
}
