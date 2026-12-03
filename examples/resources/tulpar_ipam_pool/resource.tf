resource "tulpar_ipam_pool" "tenants" {
  name          = "tenants"
  cidr          = "10.240.0.0/16"
  vni           = "31000-31999"
  prefix        = 24
  reserve_first = 10
  description   = "Networks of the tenants"
}
