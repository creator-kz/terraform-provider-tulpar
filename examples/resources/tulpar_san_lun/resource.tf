# The first free LUN two nodes of c1 see: its volume group made, shared LVM storage of VMs' disks.
data "tulpar_san_luns" "free" {
  cluster = "c1"
  free    = true
}

resource "tulpar_san_lun" "db" {
  wwid       = data.tulpar_san_luns.free.luns[0].wwid
  cluster    = "c1"
  alias      = "lun-db"
  vg         = "vg_san_db"
  storage_id = "san-db"
  nodes      = ["evi01", "evi02"]
  content    = ["images"]
  create     = true # the LUN is empty: make the volume group (the provider confirms with its WWID)
}
