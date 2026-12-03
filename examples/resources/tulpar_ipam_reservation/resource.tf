resource "tulpar_ipam_reservation" "db" {
  segment = tulpar_ipam_segment.shop.segment
  ip      = "10.240.0.50"
  name    = "db1"
  mac     = "bc:24:11:00:00:50"
}
