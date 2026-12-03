# The copies of one guest on the targets: a restore through the API takes a copy's id.
data "tulpar_backup_copies" "db" {
  cluster = "c1"
  vmid    = "101"
}

output "newest_copy" {
  value = try(reverse(sort([for c in data.tulpar_backup_copies.db.copies : format("%012d %d", c.created, c.id)]))[0], null)
}
