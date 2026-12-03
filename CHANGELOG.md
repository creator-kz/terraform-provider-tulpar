# Changelog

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
