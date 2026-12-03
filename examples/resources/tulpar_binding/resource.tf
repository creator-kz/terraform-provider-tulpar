resource "tulpar_binding" "ops" {
  subject = "group:ops@corp"
  role    = tulpar_role.ops.name
  scope   = "/pool/c1/prod/web"
  note    = "Web operators"
}
