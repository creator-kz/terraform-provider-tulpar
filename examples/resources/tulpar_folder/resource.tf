resource "tulpar_folder" "prod" {
  name = "Production"
}

resource "tulpar_folder" "web" {
  name      = "Web"
  parent_id = tulpar_folder.prod.id
}
