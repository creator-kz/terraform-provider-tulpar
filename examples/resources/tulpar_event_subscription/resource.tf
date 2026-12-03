resource "tulpar_event_subscription" "cmdb" {
  url   = "https://cmdb.corp.example/hooks/tulpar"
  types = ["vm.created", "vm.deleted"]
}
