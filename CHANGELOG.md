# Changelog

## 1.2.1 (2026-12-15)

Security maintenance for Tulpar VE 1.59.1: nothing in the resources changes.

* Built with Go 1.27.5: the `go` line of go.mod is the floor (1.2.0 asked for go 1.25.8, a line without security fixes
  since Go 1.27). With `GOTOOLCHAIN=local` an older Go stops there instead of building.
* golang.org/x/net 0.65.0, golang.org/x/text 0.45.0 and google.golang.org/grpc 1.86.0, with the modules they need — the
  fixes of the Go vulnerability database's records for them (GO-2026-7051, GO-2026-5970, GO-2026-6348 and others).
  Checked against vuln.go.dev for the packages the provider imports: what is left is GO-2025-3408 (yamux), a withdrawn
  record.
* `toolchain_test.go` keeps both floors.

## 1.2.0 (2026-12-15)

For Tulpar VE 1.59.0 or later: delivery through Argo CD. Nothing that 1.1.0 had changes.

* `tulpar_k8s_delivery` (new) — Argo CD's settings, one object a site: whether it is on (`enabled`) and the AD groups
  of its administrators (`admin_groups`). Read-only: whether it runs, its address, its high-availability mode and the
  end of GitLab's read token for it. Turned off, Argo CD is removed — its applications and projects —, the teams'
  workloads stay (said as a warning). Destroying the resource gives the groups back (`argocd-admins`) and leaves the
  switch as it is. Imported as `delivery`.
* `tulpar_k8s_delivery_project` (new) — a delivery project: the GitLab repositories it takes from (`group/project`),
  the namespaces it delivers to (each directory `deploy/<namespace>` of its repositories is an application), automatic
  sync or a manual Sync, self-heal, prune, sync windows and the AD groups of its role. Written whole: what the
  configuration leaves out is the site's default. A reserved name, a repository with `.git`, a namespace of the
  platform and a window whose schedule is not cron are refused at plan. Deleting it takes its applications out of Argo
  CD, their workloads stay. Imported by its name.
* Both need the capability `k8s.delivery` (Tulpar 1.59.0, the site licence's function k8s): an older site fails at
  plan, naming it.

## 1.1.0 (2026-12-15)

For Tulpar VE 1.58.0 or later (the address: 1.57.0): the CI/CD settings of the Kubernetes cluster and who holds the
Ingress address. Nothing that 1.0.0 had changes.

* `tulpar_k8s_ci` (new) — the CI/CD settings, one object a site: the GitLab runner's pods (`runners`) and the jobs each
  runs at once (`concurrent`), a job's CPU and memory (`cpu_request_m`, `cpu_limit_m`, `memory_request_mb`,
  `memory_limit_mb`), the runner's tags and whether it takes untagged jobs, the image builds (BuildKit without root
  rights, the jobs reach it over mTLS) and the pipelines' registry (`auto`, `gitlab` or `harbor`). Only what the
  configuration names is sent; the rest is read as it acts. Read-only: whether there is a runner, whether Harbor can be
  the registry, the registry the pipelines get and the names of the GitLab instance variables the platform sets (never
  their values). A limit below its request and `run_untagged = false` without tags are refused at plan. Destroying it
  gives the site its defaults back. Imported as `ci`. It needs the capability `k8s.ci` (Tulpar 1.58.0, the site
  licence's function k8s): an older site fails at plan, naming it.
* `tulpar_k8s_ingress` — `address`: `lb` (the balancer pair: a Traefik update without refusals) or `l2` (Cilium over
  L2), optional; left out, it stays as it acts. Destroying the resource gives the replicas back (`auto`) and leaves the
  address.
* A plan refused for missing capabilities names each function of the site's licence once.

## 1.0.0 (2026-12-08)

The first stable release, for Tulpar VE 1.38.0 or later (released with 1.39.0): every declarative object of the
site — each operation of Tulpar's API that makes an object or sets its settings — has its resource, or Tulpar's IaC
guide names why it is not declarative (a snapshot, a restore, a rule added by its position, an enrollment code…);
Tulpar checks this list against its API at each release. From 1.0.0 on a resource changes only in a major release.

* `tulpar_container` — its adapters after the first (`more_networks`: `more_networks[i]` is `net(i+1)`; one past the
  list's end is removed) and its mount points (`mounts`: a path, a storage, a size; one past the list's end is added,
  a mount point grows and moves to another storage; a path changed, a size shrunk or a mount point taken away are
  refused at plan — the API detaches no mount point of a container). Either list left out is not managed, as before.

## 0.8.0 (2026-12-08)

For Tulpar VE 1.38.0 or later: EVI's backup jobs, the AI on duty's settings and a guest by its number.

* `tulpar_backup_job` — a backup job of EVI: its schedule (EVI's calendar), its backup storage, its guests by number
  (`vmids`; empty — every guest of the cluster, `exclude` — those left out; `exclude` with `vmids` is refused at
  plan), its mode and the generations kept (`keep_last`, `keep_daily`, `keep_weekly`, `keep_monthly`; refused by
  the site on a storage of PBS, which keeps its own). The site names a new job (`backup-<12 hex>`) unless `job_id` is
  given; the job is saved whole with the ETag it was read with, so a change in the console is planned back.
  Imported by `cluster/job id`; destroying it deletes the job, not the backups made.
* `tulpar_ai_duty_settings` — the AI on duty's settings (one object): the skills' switch, the skills and the
  procedures (on, schedule, channels) the configuration names; those it does not name stay as the site has them.
  Imported as `ai-duty`; destroying it leaves the settings.
* The data source `tulpar_guest` — a guest by its number, whatever its kind: `kind` (`vm` or `container`), its name,
  node, state, template mark, pool and tags.
* The capabilities of Tulpar 1.38.0 named when missing: `guests.reads`, `evi.tasks`, `evi.backup`, `web-apps`,
  `acceptance` (the last three — the site licence's `backup`, `apps`, `acceptance`).

## 0.7.0 (2026-12-08)

For Tulpar VE 1.37.0 or later: the console's settings, on-call duty, GSM, the licence, updates and the AI assistant.

* `tulpar_settings` — a section of the console's settings (`notify`, `telegram`, `monitor`, `thresholds`, `ai`…):
  the keys `values` names (a dynamic object) are kept as written; the keys it does not name stay as the console has
  them; a key taken out goes back to the site's default; a managed key changed in the console is planned back. The
  write-only keys only through `secrets_wo` (a map; an empty value removes the secret) with `secrets_wo_version`;
  the site answers `secrets_set`. Imported by the section's name — its values that differ from the defaults;
  destroying it leaves the settings as they are.
* `tulpar_oncall` — on-call duty: the people (EVI's own accounts as `<login>@evi`; a phone as the site keeps it),
  the rotations, the overrides, the escalation and the PBX, saved whole with the page's checks. What the
  configuration leaves out stays as the site has it — the overrides set in the console (a vacation) survive an apply
  that does not name them; a person's or a rotation's field left out is the site's default. The PBX's password
  written only (`sip_password_wo`). A day's shift with a weekday, or EVI's accounts in another spelling, are refused
  before the plan.
* `tulpar_gsm` — GSM: a modem, an SMPP gateway or a provider's HTTP API (`sms_provider`: the name `provider` is
  Terraform's), the numbers of the notifications, the commands by SMS; the SIM's PIN, the gateway's password and the
  provider's key written only, each with its version; a secret never follows its address to another host unless
  written again (the site refuses, naming it).
* `tulpar_licence_key` — a licence key loaded from its text (`text_wo`), read back by what it says (customer, type,
  sockets, term, state); a new `text_wo_version` loads a new key in its place (not after an import); destroying it
  removes the key.
* `tulpar_update_source` — the source of updates: the address, the channel, the proxy with its password written only
  (`proxy_password_wo`; a password in the proxy's address is refused before the plan).
* `tulpar_ai_llm_key` — the key of the assistant's language model, written only; a key removed in the console is
  written again by the next apply; destroying it removes the key.
* The data sources `tulpar_oncall_duty` (who is on duty now and in the next two weeks, the escalations open — never a
  phone) and `tulpar_updates` (the nodes' releases, the mirror's, the update that runs). Downloading a release and
  updating the site are actions of the API (`POST /updates/check`, `POST /updates/plan`, `POST /updates/apply`).
* Several `tulpar_settings` of one section, each with keys of its own: their changes follow one another, each with
  the section's ETag as it is then (two of them broke each other's apply with 412); a managed key changed in the
  console after the plan still refuses the apply. A key the section does not have, or a write-only key among the
  values, is refused before the plan (a plan shows the values in the clear).
* A missing capability names the Tulpar that brings it (`settings`, `notify`, `oncall`, `gsm`, `licence.keys`,
  `updates`, `ai` — 1.37.0) and the licence's function (`oncall`, `gsm`, `updates`, `ai`).
* The compatibility guide has the row of 0.7.x.

## 0.6.0 (2026-12-07)

For Tulpar VE 1.36.0 or later: server provisioning, the network fabric and the controllers.

* `tulpar_bmc` — a server's BMC (Redfish): its account, its password write-only (`password_wo`,
  `password_wo_version`; the site answers only `password_set`), its TLS — a certificate no trusted CA signed is
  refused with the SHA-256 fingerprint it presents, to compare and pin in `tls_fingerprint` (`insecure` only where
  it cannot be pinned, never with a pinned one); read with its ETag and changed whole under `If-Match`.
* `tulpar_provision_server` — a server approved into the seed as a node: found by `serial` or `mac` among the servers
  that announced themselves (one never seen is refused, saying how to bring it: PXE or its BMC), approved with the
  console's checks; nothing changes in place. Destroyed — rejected while it is not installed, its approval undone
  (the node it wrote leaves the seed); an installed server stays the node it is, with a warning. Imported as
  `serial/<serial number>` or `mac/<MAC>`; `state` says where it is. A server approved already as written (by the
  seed's `match` or in the console) is taken as it is, its `cluster` and `site` read when left out; one a person
  rejected in the console is approved again by the next plan.
* The data sources `tulpar_provision_servers` (the servers with where they are; `state`), `tulpar_fabric` (a
  cluster's EVPN-VXLAN fabric from its nodes' reports: nodes, tunnels, BGP sessions, VNets, problems — never a key)
  and `tulpar_controllers` (the active node, the epoch, each standby's replica). Applying the fabric again and handing
  the controller's role over are actions of the API (`POST /fabric/apply`, `POST /controllers/handover`).
* A missing capability names the Tulpar that brings it (`provision`, `fabric`, `controllers` — 1.36.0) and the
  licence's function.
* The compatibility guide has the rows of 0.5.x and 0.6.x.

## 0.5.0 (2026-12-07)

For Tulpar VE 1.35.0 or later: configuration management — Ansible, Jenkins and Puppet.

* Ansible: `tulpar_ansible_inventory` (its hosts and groups as sets of objects, the site's VMs by tag and cluster),
  `tulpar_ansible_credential` (the secret write-only — `secret_wo`, `secret_wo_version`; an SSH key pair the console
  makes — `generate_key`, its `public_key` read back), `tulpar_ansible_project` (its files kept in the console —
  `files`, path → content, the files it does not name left — or a Git repository), `tulpar_ansible_template` and
  `tulpar_ansible_schedule`; the data source `tulpar_ansible_runs`. A definition others use is not deleted (409).
  An imported credential whose key pair the console made keeps it (`generate_key` taken as planned, not a new pair).
* Jenkins: `tulpar_jenkins_pipeline` — saved in Jenkins first, its Jenkinsfile inline or from Git, its parameters in
  their order, `enabled`; a job made in Jenkins not by the console is not taken over. `tulpar_jenkins_credential` —
  written to Jenkins only, never read back: any change makes it anew with `secret_wo` (Terraform 1.11+).
* Puppet: `tulpar_puppet_group` (the classification in order: a new group last), `tulpar_puppet_node` (a node's own
  settings), `tulpar_puppet_environment` (its code in the console — `files` — or from Git; `deploy = true` deploys it
  at each change and waits for the job; a deployment the server refused fails the apply and is planned again) and
  `tulpar_puppet_autosign` (destroying it turns autosigning off). A classification the server did not take is kept
  in the console and said as a warning.
* The data source `tulpar_cm_instances` — Ansible's runners, Jenkins' instances and Puppet's servers.
* `tulpar_service` makes the instances of `ansible`, `jenkins` (`agents`, `agent_size`) and `puppet` (`autosign`).
* The definitions' fields have the site's defaults: a field taken out of the configuration is set back, not kept.
* What the site would keep otherwise than given is refused at plan: a Jenkinsfile or Puppet's YAML with CR line ends,
  Jenkins' cron with spaces around it, a description over 300 characters (a pipeline's — 500), a flag parameter
  without `"true"`/`"false"`, choices of what is not a choice.
* A definition the site answers only in part (an application without `cm.run`: what the automation is made of left
  out) is refused at read, naming the privilege, instead of planning the missing fields at every run.
* A project's or an environment's file with CRLF line ends (the site keeps it with LF) is refused at plan, instead of
  being written again at every apply.
* A missing capability names the Tulpar that brings it (`cm` — 1.35.0) and the licence's function.

## 0.4.0 (2026-12-07)

For Tulpar VE 1.34.0 or later: Kubernetes, data services, SAN and node tuning.

* A change refused while another job of the site's platform runs (409 `busy`, with `Retry-After`) is waited out
  for up to 60 minutes without using up `retries`: one apply that changes an ingress route and a pool, or two
  pipelines at once, both get through.
* `tulpar_k8s_cluster` — the DevOps kit's Kubernetes cluster, one per site: control planes, workers, their VMs'
  sizes, Cilium's tunnel, GitLab and Harbor; applied by the component's job (up to 120 minutes), its VMs read back.
  A cluster deployed already is imported (`cluster`), not made again; destroying it takes Kubernetes down
  (`destroy_mode = "purge"` — its VMs and their data too).
* `tulpar_k8s_ingress` — Traefik's replicas (`auto` or a number; destroying it gives `auto` back);
  `tulpar_k8s_ingress_route` and `tulpar_k8s_ingress_middleware` — the ingress's routes and middlewares, each changed
  whole under `If-Match` and applied by the ingress's job; a basic-auth middleware's users are write-only
  (`users_wo`, `users_wo_version`; `users_set` says whether the site keeps them).
* `tulpar_node_tuning` — the profile and the rules enabled or disabled explicitly, one setting per site; destroying it
  leaves them as they are.
* `tulpar_service` — a data service's instance (PostgreSQL, MariaDB, Redis, Valkey, RabbitMQ, Keycloak, OpenBao):
  planned, pinned and deployed by its job; its addresses, VMIDs, hypervisors, VIPs and connections read back, its
  credentials never (the console shows them once). An instance is not changed in place: any change replaces it;
  destroying it confirms its name and deletes its VMs and data.
* `tulpar_san_lun` — a LUN attached as shared LVM storage (`create = true` makes its volume group, the provider
  confirming with its WWID), any change replaces it; `tulpar_san_iscsi_target` — an iSCSI target changed whole, its
  CHAP password write-only (`chap_password_wo`). Destroying either removes it from the seed only — the storage, the
  data and the sessions stay — and says so as a warning.
* Data sources: `tulpar_services` (the instances), `tulpar_san_luns` (the LUNs the nodes report, `free` — those a
  `tulpar_san_lun` takes), `tulpar_tuning_rules` (Tulpar's rules and the nodes', with what the site makes of each).
* Sets where the site keeps no order (a LUN's and a target's nodes, a LUN's content); a set the site keeps empty for
  «every node» keeps the nodes named; a portal written otherwise than the site keeps it (`:3260`) is refused at plan.
* What the site would rewrite is refused at plan in the form it keeps: a host in lower case, a network as its address
  (`10.1.0.0/16`, not `10.1.2.3/16`), `frame_deny` only `true`.
* A missing capability names the Tulpar that brings it (`k8s`, `services`, `san`, `tuning` — 1.34.0) and the
  licence's function.

## 0.3.0 (2026-12-03)

For Tulpar VE 1.33.0 or later: VDI.

* Resources: `tulpar_vdi_pool`, `tulpar_vdi_farm`, `tulpar_vdi_app`, `tulpar_vdi_station_group`,
  `tulpar_vdi_client_policy`, `tulpar_vdi_entitlement` — each read with the ETag of its entry in the site's seed,
  changed whole under `If-Match`, imported by its name (an entitlement — by its target, `pool:office`); a pool's
  destruction confirms its name. `tulpar_vdi_settings` — the portal, the gateways, the sessions' policies and the thin
  clients, one per site; destroying it leaves them as they are.
* Data sources: `tulpar_vdi_desktops` (a pool's desktops), `tulpar_vdi_sessions`, `tulpar_vdi_devices` (thin clients).
* What the site would rewrite is refused at plan with the form it keeps (a MAC address in lower case with colons, EVI's
  accounts as `@evi`, a station's `enabled` only `false`): a value read back otherwise fails the apply.
* A computed value the site works out from another is planned anew when that one changes (a pool's `refresh` with its
  `assignment`, its `vmid_start` with its `cluster`), not kept from the state.
* `examples/complete`: `vdi = true` gives the shop's staff a floating pool of desktops cloned from a template and its
  entitlement.
* A missing capability names the Tulpar that brings it (`vdi` — 1.33.0) and the licence's function.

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
