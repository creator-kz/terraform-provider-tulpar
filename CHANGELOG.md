# Changelog

## 0.2.0 (2026-12-03)

For Tulpar VE 1.32.0 or later: the site's own backup.

* Resources: `tulpar_backup_repository`, `tulpar_backup_target`, `tulpar_backup_media_pool`, `tulpar_backup_policy`,
  `tulpar_backup_restore_test` — each read with the ETag of its settings, changed whole under `If-Match`, imported by
  its name; one not destroyed while another names it says who.
* Data sources: `tulpar_backup_copies` (the catalog of copies), `tulpar_backup_runs`.
* An S3 target's key and an SMB repository's password are write-only attributes (`secret_key_wo`, `password_wo` with
  their `*_version`; Terraform 1.11+ or OpenTofu 1.11+): never in the plan or the state; `secret_set` tells whether the
  site keeps one.
* `examples/complete`: `backup = true` copies the shop's backups to USB disks of its node every night.
* A missing capability names the Tulpar that brings it (`backup` — 1.32.0) and the licence's function.
* Fixed: an upload repeated after a refusal (429, 503) could send an empty body — the transport still read the refused
  attempt's file on the shared offset; each attempt now reads the file with its own reader.

## 0.1.0 (2026-12-03)

The first release, for Tulpar VE 1.31.0 or later.

* Resources: `tulpar_pool`, `tulpar_folder`, `tulpar_tag`, `tulpar_role`, `tulpar_binding`, `tulpar_app`,
  `tulpar_event_subscription`, `tulpar_firewall_rules`, `tulpar_firewall_options`, `tulpar_firewall_security_group`,
  `tulpar_firewall_alias`, `tulpar_firewall_ipset`, `tulpar_sdn_zone`, `tulpar_sdn_vnet`, `tulpar_sdn_subnet`,
  `tulpar_ipam_pool`, `tulpar_ipam_segment`, `tulpar_ipam_reservation`, `tulpar_vm`, `tulpar_container`,
  `tulpar_storage_file`, `tulpar_ha`, `tulpar_availability_group`, `tulpar_drs_rule`, `tulpar_drs_settings`,
  `tulpar_node_network`.
* Data sources: `tulpar_sites`, `tulpar_clusters`, `tulpar_nodes`, `tulpar_storages`, `tulpar_storage_content`,
  `tulpar_vms`, `tulpar_containers`, `tulpar_vm`, `tulpar_networks`, `tulpar_roles`, `tulpar_privileges`,
  `tulpar_licence`.
* Every change carries an `Idempotency-Key` and the ETag read (`If-Match`); long actions wait for their tasks; applies
  of SDN, the IPAM and node networks run one at a time per cluster or node; the API's rate limits (429) are waited out
  for up to 10 minutes.
* Tested: the acceptance tests with OpenTofu 1.13.11, Terraform 1.17.3 and Terraform 1.5.7; `examples/complete`
  applied, planned again without changes and destroyed against Tulpar's API over a real EVI with OpenTofu 1.6.3 and
  Terraform 1.5.7, the provider installed from the network mirror a Tulpar console serves.
