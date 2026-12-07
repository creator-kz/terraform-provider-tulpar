data "tulpar_updates" "site" {}

# Every node on one release before the next maintenance window.
check "one_release" {
  assert {
    condition     = length(distinct([for n in data.tulpar_updates.site.nodes : n.release])) == 1
    error_message = "The nodes run different releases."
  }
}
