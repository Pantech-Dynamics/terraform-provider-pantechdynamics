# Changelog

## 0.19.1 (2027-01-02)

BUG FIXES:

- `pantechdynamics_alert_rule`: a parameter whose value is only known at apply, such as `parameters = { count = terraform_data.x.output }`, no longer fails the plan with a value conversion error. Its name is checked at plan time and its range once the value is known, before anything is sent.
- `pantechdynamics_alert_rule`: an import by id while a Pantech Pro renewal is unpaid now fails with the date to renew by, instead of succeeding with a rule that has no type, which the next plan would have replaced. A refresh of a rule already in state still keeps it with a warning.
- `pantechdynamics_alert_rule`: removing a parameter from `parameters` when the type catalogue cannot be read now fails the apply and changes nothing, so the next apply puts the parameter back to its default. Before, the apply succeeded with a warning and the rule kept the old value with no later plan to fix it.

## 0.19.0 (2027-01-02)

FEATURES:

- **New resource:** `pantechdynamics_alert_rule`, a rule of Monitoring and alerts (part of Pantech Pro) that tells people when something unusual happens in your organization: many servers created (`vm_burst`) or deleted (`delete_burst`) in a short time, a spend spike or budget (`spend_spike`), a sign-in from a new country (`sign_in_new_country`), failed sign-ins (`failed_sign_ins`), an API key used from a new address (`api_key_new_location`), a team change (`team_change`), SSH or RDP open to the internet (`risky_network`) or high outbound traffic (`high_egress`). `enabled`, `parameters` (a map of whole numbers; the ones left out take the type's defaults, and `effective_parameters` reports them all), `channels` (`email`, `email_recipients`, `inbox`, `webhook`; left out, email and inbox to the owners and admins) and `cooldown_minutes` (5 to 10080, default 60) change in place, and an update sends only what changed, because any change starts the rule over. The type and each parameter's name and range are checked at plan time against the catalogue the API publishes, and removing a parameter from the map puts it back to its default. Each type is one rule per organization: a second one is refused with an error that names the existing rule and how to import it. An organization without Pantech Pro gets a "Pantech Pro required" error; while a Pro renewal is unpaid and in grace, changes fail with "Pantech Pro renewal failed" and the date to renew by, and a refresh keeps the state with a warning (the rule keeps running). A create is retried safely: the API replays it on its Idempotency-Key. Import by id (`alr_...`) or by type. Alerts only tell; nothing is ever blocked or changed.
- **New data source:** `pantechdynamics_alert_types`, every alert type with its title, description, how often it is checked, severity, and parameters with their defaults and ranges.
- **New resource:** `pantechdynamics_kubernetes_cost_insights`, whether a Kubernetes cluster's costs are collected by namespace and workload (on for every cluster until turned off). `enabled = false` stops collection and removes the cluster's read-only cost add-on; `state`, `usage_available` and `last_sample_at` report how collection is going. Destroying it only removes it from state. Import by the cluster's id.
- **New data source:** `pantechdynamics_kubernetes_cluster_costs`, what a cluster's nodes cost over a window of days (`from`, `to`, at most 92 days; the last 30 by default) split between your namespaces or workloads (`group_by`), idle capacity and what runs the cluster itself, with each day and a forecast for the month. Amounts are in minor units, excluding VAT, and null when the nodes cannot be priced right now.

ENHANCEMENTS:

- Access policies accept the new actions `alerts:Read`, `alerts:Manage`, `kubernetes:ReadCosts` and `kubernetes:ManageInsights` (checked against the live catalogue as before), and the new managed policy `pol_pantech_alerts_manager` (read everything, and manage alert rules) can be attached with `pantechdynamics_access_policy_attachment`.

NOTES:

- Cost insights are kept as their own resource rather than an attribute of `pantechdynamics_kubernetes_cluster`: reading them needs `kubernetes:ReadCosts`, which an API key that manages clusters may not have, and the cluster resource keeps working without it.

## 0.18.0 (2026-12-27)

BREAKING CHANGES:

- `pantechdynamics_database`: `storage_tier` and `provisioned_iops` are removed, and so is `provisioned_iops` of `pantechdynamics_database_engines`: the provisioned-IOPS storage tier is no longer offered. Remove them from your configuration. Databases that already have the tier keep it.
- `base_url` must use https, so the API key is never sent unencrypted. Plain `http://` is refused with an error on `base_url` that says how to fix it, except for `localhost`, `127.0.0.1` and `::1` (local development and tests). The provider also no longer follows HTTP redirects: the API never sends one, and following it could send the API key to another address.
- The provider binary now serves its published address, `registry.terraform.io/Pantech-Dynamics/pantechdynamics` (it announced `pantechdynamics/pantechdynamics`). Installs from the registry are unaffected. If you build the provider yourself and use `dev_overrides` in `~/.terraformrc`, key the override by `"Pantech-Dynamics/pantechdynamics"`.

FEATURES:

- **New resource:** `pantechdynamics_image`, a custom image of one of your servers: made from a stopped instance (`source_instance_id`) or a snapshot of an instance's main disk (`source_snapshot_id`), to launch identical instances from with `image_id`. Apply waits until it is `available`; `status`, `size_bytes` (billed per GiB-month at the snapshot rate), `min_disk_gb`, `source_image_id` and `zones` are read back. `name` and `description` change in place; a new source replaces it. Destroying it waits until it is gone, first letting an image still being made finish. Import by id. Where custom images are enabled for your organization.
- **New resources:** `pantechdynamics_tunnel`, `pantechdynamics_tunnel_domain` and `pantechdynamics_tunnel_credential`: a public HTTPS address for a service on your own machine without opening a port. A tunnel reserves a name (or a random one) and reports `hostname`, `url`, `status` and the `run_command` that serves it; `description` changes in place. A tunnel domain serves the tunnel at your own host name: it lists the DNS `records` to publish, reports `status` and `serving`, and attaches or detaches `certificate_id` in place (import by `<tunnel_id>/<domain_id>`). A credential logs the client in: `enrollment = true` (recommended) returns a one-time `enrollment_code` valid 15 minutes, otherwise a long-lived `secret`; both are sensitive, set only at creation and never read again, and destroying the credential revokes it. A credential revoked outside Terraform is planned again. Where tunnels are enabled for your organization (closed beta: `TUNNELS_NOT_ENABLED` otherwise).
- **New data sources:** `pantechdynamics_tunnels` (your tunnels with their connections, traffic this month and custom domains) and `pantechdynamics_tunnel_summary` (usage this billing period, free and billable tunnels and data, limits, prices, and whether visitors see a warning page).
- **New data source:** `pantechdynamics_apps`, the one-click app catalogue with each app's minimum plan, image, ports and settings, optionally filtered by `category`.
- **New data source:** `pantechdynamics_rate_card`, every published price: meters, plans' monthly prices and fixed charges, in NGN and USD (or one, with `currency`). Prices exclude VAT.
- **New data source:** `pantechdynamics_ip_preset`, the address ranges of a managed preset (`cloudflare`), for places the presets cannot be used directly.

ENHANCEMENTS:

- `pantechdynamics_function`: `runtime` accepts `go1.27` (Go 1.27). `go1.25` is deprecated: existing functions keep it and plan no change, and it still deploys; move Go functions to `go1.27` when convenient.
- `pantechdynamics_instance`: `user_data` runs cloud-init user data once at the first boot (the text itself, at most 10 KiB, starting with `#cloud-config`, `#!`, `#cloud-boothook`, `## template: jinja` or `Content-Type: multipart/mixed`, checked at plan time). It is sensitive and never returned by the API; `user_data_present` reports whether the instance has user data, and turning false while `user_data` is set (a rebuild outside Terraform) plans a replacement. Changing `user_data` replaces the instance, because user data runs only at the first boot and this provider does not rebuild disks. An imported instance that has user data adopts the configured value without being replaced.
- `pantechdynamics_instance`: `image_id` launches from an image by id, such as a custom image (`cimg_...`), instead of `image_slug`; the two cannot be combined. `custom_image_id` reports the custom image an instance runs. `image_slug` is now optional (it is read back when you use `image_id` or `app_slug`); an instance still needs one of `image_slug`, `image_id` or `app_slug`, checked at plan time before anything is ordered.
- `pantechdynamics_instance`: `app_slug` installs a one-click app at the first boot on the app's own image, configured once by `app_settings` (`admin_email`, `domain`, `admin_access_cidr`, `public_ip`); changing either replaces the instance. The read-only `app` block reports the app's version, URL, admin mode, whether the admin page is still locked to your address, and the firewall rules made for it. The administrator password is never read by the provider and never enters the state. `user_data`, `image_id` and `encrypted = true` cannot be used with `app_slug`, checked at plan time. Importing an app instance adopts its `app_slug`.
- `pantechdynamics_instance`: for a one-click app in a VPC subnet, the `app` block reports `subnet_id`, `subnet_access` (`configured_by_customer` or `not_configured`), `required_subnet_rules` (each rule's ports, source, suggested `number` and whether the subnet already admits it, `present`) and `added_subnet_rule_ids`. A subnet rule admits traffic to every server in the subnet, so the platform never adds these rules by itself and the provider never asks it to: add them with `pantechdynamics_firewall_rule` (ideally in a subnet of the app's own), or through the API or CLI, which require you to acknowledge the subnet-wide effect. `app_settings.public_ip` gives a static address only and opens nothing by itself; `app.firewall_managed` is always false in a VPC. Destroying such an instance waits until the instance itself is gone: the platform releases its address first and deletes it about a minute later, so the subnet it sits in can be destroyed after it.
- `pantechdynamics_tunnel_credential`: `login_command` never carries a secret (it reads it from `PANTECH_TUNNEL_CREDENTIAL` on standard input); it stays sensitive. `pantechdynamics_tunnel_domain`: a domain whose host name is verified on another tunnel ends `failed`.
- `pantechdynamics_database`: `engine = "valkey"` creates a Managed Valkey database (an in-memory key-value store that speaks the Redis protocol), where it is enabled for your organization. `eviction_policy` (`noeviction`, the default, or `allkeys-lru`, `volatile-lru`, `allkeys-lfu`, `volatile-lfu`, `volatile-ttl`) changes in place and is refused at plan time for the SQL engines. `connection_uri` is the TLS URI without the password. `pantechdynamics_database_engines` lists `default_eviction_policy` and `eviction_policies`.
- `pantechdynamics_load_balancer`: an https appliance load balancer can now protect your site, all changed in place with one request: a web application firewall (`waf` block: `mode`, `paranoia`, `fail_closed`, `body_inspect_limit_kb`, `disabled_rule_ids` and `exclusion` blocks), up to 10 `rate_limit` blocks, `ip_allow` and `ip_deny` lists, country rules (`geo`: `block_countries` or `allow_countries`), `trusted_proxies` (`preset = "cloudflare"`, your own `cidrs`, `header`) and `cidr_presets`. The WAF needs a load balancer built for it, so add the `waf` block when you create it; turning the WAF on for a load balancer created without it is refused at plan time with how to fix it. The read-only `appliance` (`vcpu`, `memory_mb`, `waf_capable`) and `waf_status` report the appliance and the WAF engine. Every limit and format the API checks is checked at plan time.
- `pantechdynamics_load_balancer`: a create or update the API refuses field by field (`INVALID_NAME`, `INVALID_ALGORITHM`, `INVALID_PORT`, `INVALID_CIDR`, `TOO_MANY_CIDRS`, `IPV6_NOT_SUPPORTED` and the security codes) now reports each field on its own attribute or block, with the code and request id.
- `pantechdynamics_security_group`: a rule can take `source_preset = "cloudflare"` instead of `cidr`, to accept traffic only from Cloudflare's ranges, kept current by the platform. The API stores one rule per range; the plan shows the one rule you wrote, and the platform's updates to the ranges never show as a change.
- `pantechdynamics_images` and `pantechdynamics_image`: your organization's custom images are listed with `visibility = "private"`, `description`, `status`, `size_bytes`, `min_disk_gb` and `source_image_id`. `pantechdynamics_image` looks an image up by `slug`, `id` or `name`.
- `pantechdynamics_disk_offerings`: each offering reports `monthly_price_minor` (a 730-hour month, per gigabyte for a customized offering), and the optional `currency` argument (`NGN` or `USD`) prices them in that currency instead of your organization's.
- `pantechdynamics_instance` (data source): `user_data_present` and `custom_image_id`, as on the resource. The user data itself is never returned.
- Programs that embed the provider (such as a bridge that generates another tool's provider from it) can import `github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/provider`: `provider.New(version)` is the provider Terraform runs, and `provider.NewWithUserAgent(version, product)` also puts the program's own product token (for example `pulumi-pantech/1.0.0`) in front of the provider's in the User-Agent. Terraform users see no change.
- `pantechdynamics_iam_actions`: `destructive` marks actions that delete or revoke something; an AI app's API key needs the delete scope for them, and the managed policy `pol_pantech_deny_delete` denies them. Access policies accept the new actions (`images:*`, `tunnels:*` including `tunnels:ManageDomains`, `tunnels:RemoveDomain`, `tunnels:ManageCredentials`, `tunnels:RevokeCredential`, `load_balancers:UpdateSecurity`, `load_balancers:ReadWafEvents`, `instances:AppCredentials`), checked against the live catalogue as before, and can be attached as the new managed policies `pol_pantech_tunnel_manager`, `pol_pantech_registry_admin` and `pol_pantech_webhook_manager`.

NOTES:

- An `Idempotency-Key` is now optional on every DELETE. The provider keeps sending one, so a retried delete still replays the original request.
- Built with Go 1.27.5, with `golang.org/x/net` v0.64.0, `golang.org/x/text` v0.44.0 and `google.golang.org/grpc` v1.83.2 (and, for the documentation tool, `goldmark` v1.7.17), clearing every known vulnerability in the provider and its tools.

## 0.17.0 (2026-12-21)

FEATURES:

- **New resource:** `pantechdynamics_database_encryption_key`, your own encryption key for databases, used as `kms_key_id` on an encrypted `pantechdynamics_database`. `enabled = false` stops databases that use it from starting; running ones keep running. Destroying it deletes the key for good, which the API refuses while a database or snapshot uses it. Import by id.
- **New resource:** `pantechdynamics_database_private_endpoint`, a private address for a database in another of your VPCs. Billed by the hour as a server of the smallest plan. Import by `<database_id>/<endpoint_id>`.

ENHANCEMENTS:

- `pantechdynamics_database`: `custom_port`, `charset`, `collation`, `timezone` and `initial_database_name` set up a new database's server; changing one replaces the database. `audit_logging_enabled` keeps an audit log on the server and `auto_pause_minutes` (15 to 10080) stops a database nobody is connected to, both changed in place. `storage_tier = "provisioned_iops"` with `provisioned_iops` sets the data disk's IOPS where the new `provisioned_iops` of `pantechdynamics_database_engines` lists amounts.
- `pantechdynamics_database`: `publicly_accessible = true` makes a database in a VPC subnet reachable from the internet at `public_endpoint`, from the addresses its access rules allow, changed in place. The public address is billed while it is held.
- `pantechdynamics_database`: `encrypted = true` encrypts the data disk at rest, with its snapshots and backups, where the platform offers it. Changing it replaces the database. `kms_key_id` uses your own key.
- `pantechdynamics_database`: `primary_database_id` creates a read replica, on a different server from its primary. A replica takes its primary's admin login and password, so `password_wo` is now optional: required for a database, refused on a replica. `ha_enabled` keeps a standby on another server host in the same zone, billed as a second database of the same plan; it is not offered in zones with private networks. `standby_zone_id` reports the standby's zone and `replica_role` is `replica` or `standalone`.
- `pantechdynamics_database`: `pooling_enabled`, `pool_mode` and `pool_size` now run a connection pooler on the database's server (port 6432 on PostgreSQL, 6033 on MySQL and MariaDB, at the database's hostname, same logins and TLS) and are updated in place. On a new database the pooler is turned on once it runs; a stopped database is started for the change and stopped again. `pooled_port` is set once the pooler runs. `pool_mode` accepts `transaction` or `session` and `pool_size` 1-500, checked at plan time. The pooler is billed while it runs: the database's vCPUs, at least 2, at USD 0.0165 per vCPU-hour.

## 0.16.0 (2026-12-16)

ENHANCEMENTS:

- `pantechdynamics_domain_tlds`: `privacy_minor`, privacy's (ID protection's) price a year where the TLD prices it (0 when it adds nothing: free, always on, or included in the prices).
- `pantechdynamics_domain`: where the TLD prices privacy, the plan's price warning includes it for every year (`privacy = false` leaves it out). Turning `privacy` on for a domain that has it off now buys one year of it through the platform's privacy order, paid from your organization's credit before privacy is turned on, and the apply waits for that order (it stops with a payment link if your credit is short, like a registration). Turning it off stays a free settings change; nothing is refunded and it is not charged at the next renewal.

## 0.15.0 (2026-12-06)

FEATURES:

- **New resource:** `pantechdynamics_goal`, a goal for which Pantech proposes changes every 15 minutes, each with its monthly effect and risk: stop instances on a schedule (`stop_on_schedule`), right-size (`rightsize`), stop idle instances (`stop_idle`) or remove old volumes and snapshots (`cleanup_storage`). Nothing changes until a person approves a proposal, unless `approval_mode` (`ask_every_change` by default, `allow_low_risk`, `allow_all`) lets some run without asking; a delete always needs a person. `status` pauses and resumes it in place, as does `approval_mode`; a change to `name`, `kind` or `template` replaces it. The template is checked against the kind at plan time. Import by id. A goal Pantech paused (`paused_by_pantech`) is resumed only by Pantech support: the provider never asks the API to resume it, a plan that sets `status = "active"` on it is refused with a clear error before anything is sent, and leaving `status` out or setting `"paused"` plans nothing. Needs `goals:Create`, `goals:Update` and `goals:Delete`.
- **New data source:** `pantechdynamics_goals`, the organization's goals with what each covers, its approval mode and why it is paused. Needs `goals:Read`.
- **New data source:** `pantechdynamics_resource_map`, everything the organization runs (instances, volumes, networks, subnets, public IPs, load balancers, databases, buckets, Kubernetes clusters, functions) with what each has cost this month so far, and how they connect: configured links and the traffic measured between your own instances over the last 24 hours. Kinds that could not be read in time are named in `partial`. Needs `instances:Read`, and `billing:Read` for costs.

ENHANCEMENTS:

- `pantechdynamics_instance_sizing`: new read-only `partner_recommendation`, true when our sizing partner's recommendation produced or agreed with the advice, and the `idle` verdict for an instance that did almost nothing for a week (no plan is suggested, and nothing is stopped for you).
- Access policies: the `goals:Read`, `goals:Create`, `goals:Update`, `goals:Delete` and `goals:Approve` actions, and `goals:*`, in the examples of the actions' description and the validation tests.

## 0.14.0 (2026-12-04)

FEATURES:

- **New data source:** `pantechdynamics_instance_sizing`, what an instance costs a month and so far this billing period, how much of its plan it uses, whether the plan is the right size (`verdict`), and a better-fitting plan with its price and how to get there. Made for `check` blocks and reports; nothing about the instance changes. Needs `instances:Read`.

ENHANCEMENTS:

- `pantechdynamics_images` and `pantechdynamics_image`: new read-only `agent_zones`, the zones where an instance from the image can have the Pantech agent. Windows Server lists only the zones where its image sets the agent up on first boot. With an older API it falls back to every zone in `zones` for images that support the agent.
- `pantechdynamics_images` and `pantechdynamics_image`: new read-only `dynamic_ip_zones`, the zones where an instance from the image can have a dynamic IP (`dynamic_ip`). The same as `agent_zones`, and empty for an image that runs the agent but does not offer a dynamic IP (Ubuntu 20.04 and 22.04, CentOS Stream 9 and 10, Rocky Linux 8 and openSUSE Leap 15.5). With an older API it falls back to `agent_zones`.

## 0.13.0 (2026-12-01)

FEATURES:

- **New data source:** `pantechdynamics_instance_access`, who connected to an instance's SSH (port 22) and RDP (port 3389) ports over the last seven days: one entry per source address and port, with its connection count, first and last hour seen, and country and network when known, the most frequent first (at most 200). `available` is false where the instance's host does not record access. Recorded from connection metadata on the host, never what a connection carried. Needs `instances:Read`.

## 0.12.1 (2026-11-30)

BUG FIXES:

- `pantechdynamics_function_secret`: a create whose answer was lost (a transport error or 5xx) adopts the secret when it already holds the planned value, instead of failing and leaving it unmanaged.
- `pantechdynamics_function_secret`: a value changed outside Terraform is now detected even when the configured value is empty.
- `pantechdynamics_function`: the `url` and `default_url` patterns show in the generated docs.

## 0.12.0 (2026-11-30)

FEATURES:

- **New resource:** `pantechdynamics_function_secret`, a secret every function of the organization gets as an environment variable, changed without a deploy. The value is sensitive and kept in state only; a value changed outside Terraform shows as a change (by its digest), and a secret deleted outside Terraform is created again. Changing the value updates it in place; changing the name replaces it. Import by name.

ENHANCEMENTS:

- `pantechdynamics_function`: new computed `default_url`. `url` is now the readable `https://<name>-<project code>.fn.pantechdynamics.com`; the earlier URL stays as `default_url` and keeps working.

## 0.11.0 (2026-11-29)

FEATURES:

- **New resource:** `pantechdynamics_function`, a serverless function and the code it serves.
  - Code is one inline file (`source_code` + `source_filename`), or a zip of a folder (`source_zip` + `source_zip_hash`) whose `package.json`, `requirements.txt`, `go.mod`, `Gemfile` or `composer.json` is installed when it builds.
  - Runtimes: `nodejs22`, `nodejs24`, `python3.12`, `python3.13`, `python3.14`, `bun1.3`, `go1.25`, `ruby3.3` and `php8.4`.
  - Changing the code, `runtime`, `handler`, `memory_mib`, `timeout_seconds`, `environment` or `secret_environment` builds a new version and waits until it serves. A failed build is an error carrying the build's message, and the version that was serving keeps serving.
  - `auth` and `max_concurrency` change in place; `name` and `zone_id` replace the function.
  - Read follows the serving version, so runtime, handler, settings and plain variables changed outside Terraform show as drift. Secret values stay in state only.
  - Supports `timeouts` and import.
- **New resource:** `pantechdynamics_function_key`, a key callers send to a function whose `auth` is `key`. The key is kept in state as sensitive; destroying the resource revokes it. Import as `<function_id>/<key_id>`.
- **New resource:** `pantechdynamics_function_schedule`, which calls a function on a cron or `rate(...)` timetable in a time zone, with optional JSON `input`. `enabled = false` pauses it. Import as `<function_id>/<schedule_id>`.

## 0.10.0 (2026-11-28)

FEATURES:

- `pantechdynamics_bucket`: new optional `encryption` attribute (`"none"` default or `"sse_s3"`), validated at plan time and changeable in place, to enable default server-side encryption for newly written objects. The `pantechdynamics_bucket` data source exposes `encryption` as well.
- `pantechdynamics_object_storage_key`: new `permissions` (`"read_write"`, `"read_only"`, or `"write_only"`, backward-compatible with `read_only`), `prefixes` (restrict access to specific object key prefixes), and `expires_at` (RFC 3339 automatic expiration timestamp). All three replace the key when changed. Clarified that `buckets` accepts bucket names rather than `bkt_` ids.
- **New resource:** `pantechdynamics_object_storage_settings`, managing organization-wide `block_public_access` in place (`PATCH /object-storage/settings`). Destroying the resource removes it from state and leaves the setting as configured, with a warning. Supports import.
- **New resource:** `pantechdynamics_bucket_share`, granting another Pantech Dynamics organization `read_only`, `write_only`, or `read_write` access to a bucket or specific key `prefixes`, with an optional `expires_at`. Changing any argument replaces the share; destroy revokes it. Import as `<bucket_id>/<share_id>`.
- **New data source:** `pantechdynamics_shared_buckets`, listing buckets shared with your organization along with `share_id`, `bucket_id`, `bucket_name`, `owner_organization_id`, `region`, `endpoint`, `permissions`, `prefixes`, `expires_at`, `created_at`, and `s3_bucket_ref`.
- **New resource:** `pantechdynamics_bucket_notification`, subscribing a `webhook` or `function` to `object.created` and/or `object.removed` events with optional `prefix` and `suffix` filters and an `enabled` toggle. `events`, `prefix`, `suffix`, and `enabled` change in place; `bucket_id`, `name`, `target_type`, and `target_id` replace it. Import as `<bucket_id>/<notification_id>`.
- **New resource:** `pantechdynamics_bucket_domain`, attaching a custom `hostname` and Certificate Manager `certificate_id` with static website settings (`index_document`, `error_document`, `spa_mode`, `cache_ttl_seconds`) to a bucket. `certificate_id`, `index_document`, `error_document`, `spa_mode`, and `cache_ttl_seconds` change in place; `bucket_id` and `hostname` replace it. Import as `<bucket_id>/<domain_id>`.

BUG FIXES:

- Object storage status lookup now calls `GET /object-storage` matching the public API route.

## 0.9.0 (2026-11-25)

FEATURES:

- `pantechdynamics_snapshot_schedule`: new `database_id`, for automatic snapshots of a database's data disk.
- **New resource:** `pantechdynamics_cloud_connection`, a read-only Pantech Migrate connection to an account in another cloud. `cloud` (the API's `provider`, which Terraform reserves: `aws` by default, `gcp`, `azure`, `huawei`, `digitalocean`, `hetzner`, `linode`, `vultr`, `contabo` or `openstack`, checked at plan time) replaces it; `name` changes in place. Read-only `status`, `failure_code`, `failure_message`, `external_account_id`, `access` (`federated` or `agent`), `issuer_url`, `audience`, `subject`, `quick_create_url`, `setup_template` (the CloudFormation template, gcloud or Azure CLI script, or steps), `setup_template_format`, `setup_files`, `permissions`, and for agent clouds `agent_image`, `agent_token_variables`, `agent_token_how_to`, `agent_enroll_command`, `agent_run_command` and `agent_container_command`. Destroy removes the connection and its scans; plans made from it stay. Import by id (`ccn_...`).
- **New resource:** `pantechdynamics_cloud_connection_federation`, what a federated connection's setup printed: exactly one of `role_arn` (AWS), `gcp`, `azure` or `huawei` (checked at plan time). Create and update wait until Pantech has verified the access (`timeouts` for create and update, default 10m); a failed check stops the apply with the API's message and the next apply sends it again. Separate from the connection so one configuration can create the connection, run its setup with the other cloud's provider, and feed the result back. Destroy only removes it from state. Import by the connection's id.
- **New data source:** `pantechdynamics_cloud_providers`, the clouds Pantech Migrate can connect, how each is read, and whether a scan reads its spend and people.

NOTES:

- Scans, plans, bucket imports, server copies, database imports and Kubernetes moves are one-shot jobs and are not modelled as resources; use the `pantech migrate` CLI or the API. The Pantech Migrate agent's one-time enrollment code is not modelled either (`pantech migrate agent enroll`).

## 0.8.0 (2026-11-24)

FEATURES:

- **New resource:** `pantechdynamics_dynamic_ip`, enabling Dynamic IP (a rotating outbound public IPv4 address while inbound traffic keeps using the instance's static address) on a running standard instance. `instance_id` (`vm_...`, checked at plan time) replaces it; `schedule` (`every_12_hours` +60%, `daily` +50%, `weekly` +40%, `monthly` +30%), `connections` (`keep` default or `move`), and `on_demand` (default `false`) change in place. Create saves pending state immediately and polls until `active` or `degraded`; read removes it from state when `off` or not found; destroy disables it and polls until `off`. Read-only `state`, `current_address`, `next_rotation_at`, `last_rotated_at`, `surcharge_percent`, `on_demand_used`, `on_demand_limit`, and `failure_reason`. Import by instance id (`vm_...`). `timeouts` for create (default 15m) and delete (default 5m).
- **New data source:** `pantechdynamics_dynamic_ip`, reading an instance's Dynamic IP configuration, current rotating outbound address, quota counters, and recent rotation `events`.
- `pantechdynamics_instance`: new optional creation-time `dynamic_ip` block (`schedule`, optional `connections` default `keep`) to enable Dynamic IP as soon as a new standard instance starts. Validated at plan time to require an explicit `security_group_id` and reject VPC instances (`subnet_id`/`network_id`). Changing it replaces the instance; use `pantechdynamics_dynamic_ip` to manage Dynamic IP independently and in place.
- **New resource:** `pantechdynamics_bucket`, an S3-compatible object storage bucket (closed beta; an organization outside it gets `OBJECT_STORAGE_NOT_ENABLED` with a hint). `name` (checked at plan time; shared by every customer), `region` and `object_lock` replace it; `quota_bytes` (0 is no limit), `versioning`, `public_prefixes`, `tags`, `cors_rules`, `lifecycle_rules`, and `default_object_lock` (requires `object_lock = true`, validated at plan time) change in place. Read-only `endpoint`, `state`, `created_at`. `force_destroy` (default `false`) lets destroy delete the objects too; without it a non-empty bucket cannot be destroyed. Storage is billed per GiB stored, measured hourly. Import by id (`bkt_...`) or name. `timeouts` for create, update and delete.
- **New data source:** `pantechdynamics_bucket`, looking up an existing object storage bucket by `id` or `name` and exposing `region`, `endpoint`, `state`, `quota_bytes`, live `size_bytes` and `object_count`, `versioning`, `object_lock`, `public_prefixes`, `tags`, and `created_at`.
- **New resource:** `pantechdynamics_object_storage_key`, an S3 access key, optionally `read_only` and limited to `buckets`. Every argument replaces it. **The secret is shown only at create and is kept in state as the sensitive `secret_access_key`.** A key revoked outside Terraform is removed from state. Destroy revokes it. Import by id (`osk_...`), with the secret null.

ENHANCEMENTS:

- `pantechdynamics_domain`: the `accept_terms` description names the Domain Registration Agreement and links it (https://pantechdynamics.com/legal/domain-registration).

BUG FIXES:

- `pantechdynamics_public_ip`: when no public address can be attached, the API now answers `PUBLIC_IP_UNAVAILABLE`; the error says to try again later and keeps the failed address in state so the next apply replaces it (`IP_POOL_EXHAUSTED` from older API versions is handled the same way).
- `pantechdynamics_network`: the description no longer refers to the platform's address pool.

## 0.7.0 (2026-11-10)

FEATURES:

- **New resource:** `pantechdynamics_dns_zone`, a hosted zone on Pantech DNS, on Pantech's own name servers (two per zone). `name` (lower case, no trailing dot; changing it replaces the zone) and `description` (changes in place). Create waits until the zone leaves `pending` and has its `name_servers`; set those at the registrar to make it `active`. Read-only `status`, `failure_code`, `name_servers`, `domain_id`, `record_count` and `created_at`. Destroy waits until the zone is gone. Import by id (`dnsz_...`). `timeouts` for create and delete.
- **New resource:** `pantechdynamics_dns_record`, a record set (every value of one name and type): `zone_id`, `name` and `type` (`A`, `AAAA`, `CNAME`, `MX`, `TXT`, `SRV`, `CAA`, `NS`, `PTR`) replace it; `ttl` (default 300), `values` (a set), `allow_private` and `comment` change in place. Create and update wait until the change is live (`status = "active"`) and fail with the record's `failure_code` when it is refused. Names and values are compared the way the DNS server stores them, so `"Mail.Example.com"` and `"mail.example.com."` do not show a change. Every update is sent with `If-Match: <version>`, so a change made elsewhere since the last refresh is refused (`VERSION_CONFLICT`) instead of overwritten. Values are checked against their type at plan time, as are private addresses without `allow_private` and a CNAME at the apex. Import as `<zone_id>/<record_id>` or `<zone_id>/<name>/<type>`.
- **New resource:** `pantechdynamics_domain`, a domain registered through Pantech. **Registering charges your organization's credit and cannot be undone**; the plan warns with the listed price. `accept_terms` must be `true`. `name` and `years` (1-10) apply at registration; `contact` (sensitive), `auto_renew`, `transfer_lock` and `privacy` (all default `true`) change in place; `name_servers` set means custom name servers, unset means Pantech DNS. Create waits for the order (default timeout 30 minutes); a failed order reports its failure code, leaves nothing in state, and its amount is returned to credit. A create that finds the domain already in the organization takes it into state without a second order. **Destroy does not release the domain**: it only removes it from state, with a warning at plan and at apply. Import by id (`dom_...`).
- `pantechdynamics_domain`: when your credit does not cover the order, it waits up to an hour for payment. In US dollars your saved card is charged the difference (a confirmation link appears only if your bank asks for one); in naira, add credit. The apply stops with what to do, and the next apply takes the domain into state once it is paid. Some endings (the `.ng` family among them) take at most 5 years per order for organizations billed in naira.
- **New data sources:** `pantechdynamics_dns_zone` and `pantechdynamics_domain` (by id or name), `pantechdynamics_dns_records` (the record sets of a zone, optionally by `type` and `name`) and `pantechdynamics_domain_tlds` (the TLDs Pantech sells, with yearly prices in minor units).
- **New resource:** `pantechdynamics_container_registry_namespace`, your organization's one namespace in the Pantech container registry (images are `<registry_host>/<name>/<repository>:<tag>`). `name` and `create_on_push` (default `true`) change in place; a rename warns at plan time and is refused once a repository exists (`REGISTRY_NAMESPACE_LOCKED`, reported on `name` with the namespace you hold). Read-only `registry_host`, `repository_count`, `storage_bytes`, `storage_limit_bytes`, `repository_limit`, `created_at`. **A namespace cannot be deleted: destroy only removes it from state**, with a warning. Import by name.
- **New resource:** `pantechdynamics_container_repository`: `name` (replaces it), `description`, `visibility` (`private` default or `public`), `immutable_tags` and a `retention` block (`keep_last`, `untagged_after_days`, `keep_pattern`; removing the block clears the policy) change in place. Read-only `namespace`, `full_name`, `tag_count`, `storage_bytes`, `last_pushed_at`, `status`. Destroy deletes every image in it and waits until it is gone. Import by id (`crr_...`) or by name.
- **New resource:** `pantechdynamics_container_registry_token`, a pull or push credential for CI and clusters, optionally limited to `repositories` and with an `expires_at`. Tokens cannot change, so every argument replaces the token. **The secret is shown only at create and is kept in state as the sensitive `secret`; treat the state as a secret.** A token revoked outside Terraform is removed from state, so the next apply issues a new one. Destroy revokes it. Import by id (`prt_...`), with `secret` null.
- **New data sources:** `pantechdynamics_container_repository` (by id or name) and `pantechdynamics_container_repositories` (every repository, including those created by a push).
- **New resource:** `pantechdynamics_team`, a named group of members (`name`, `description`, both in place; read-only `member_count`), and `pantechdynamics_team_membership`, one member of one team (`team_id` and `user_id` replace it; import as `<team_id>/<user_id>`). Destroying a membership takes the member out of the team, not out of the organization.
- **New resource:** `pantechdynamics_access_policy`: allow and deny statements (`actions`, `resources` by id or `name:<glob>`, optional `conditions` on `source_ip` and `mfa`) written as `statement` blocks or as `policy_json`, exactly one of the two. Statements are compared by meaning, so reordered actions, duplicates or another spelling of a CIDR (`102.89.1.2` and `102.89.1.2/32`) do not show a change; `policy_json` always shows the normal form. Actions, resources, CIDRs, sids and the limits (20 statements, 50 actions and resources, 20 CIDRs) are checked at plan time, and actions also against the published catalogue. Updates are sent with `If-Match: <version>`, so a change made elsewhere is refused (`VERSION_CONFLICT`) instead of overwritten. Pantech-managed policies (`pol_pantech_*`) cannot be resources. Import by id.
- **New resource:** `pantechdynamics_access_policy_attachment`, a policy (your own or a managed `pol_pantech_*`) attached to a `member` or a `team`; every argument replaces it. Import as `<policy_id>/<principal_type>/<principal_id>`.
- **New resource:** `pantechdynamics_access_settings`, the organization's `member_baseline` (`read` or `none`). **Destroy leaves the setting unchanged**, with a warning.
- **New data sources:** `pantechdynamics_access_policy` (by id or name, managed policies included), `pantechdynamics_iam_actions` (the action catalogue, optionally one `service`) and `pantechdynamics_access_policy_document`, which builds normal-form policy JSON from `statement` blocks without calling the API.
- **New resource:** `pantechdynamics_certificate`, a public TLS certificate issued free through Pantech and renewed automatically. `names` (1-100, wildcards as `*.example.com`, checked at plan time), `key_type` (`ecdsa-p256` default, or `rsa-2048`) and `exportable` replace it; `description` changes in place. Names in a Pantech DNS zone are validated by Pantech; for any other name `validation_records` lists the CNAME (`name`, `type`, `value`) to add at your DNS host. Create waits until the certificate is issued (`wait_for_issuance`, default `true`, create timeout 20 minutes); a certificate still validating when the wait ends is kept with a warning listing the CNAMEs, and a failed one is an error with its `failure_code`. A delete refused because a Pantech service uses the certificate (`CERTIFICATE_IN_USE`) names what uses it. Import by id.
- **New resource:** `pantechdynamics_certificate_import`, your own certificate and key (`certificate_pem`, `chain_pem`, sensitive `private_key_pem`), checked at plan time (the key must match the certificate, which must not have expired). Changing a PEM re-imports in place for the same names; a re-import made outside Terraform is detected by fingerprint and set back. **The private key is kept in state.** Import by id; the configured PEMs are then recognised by fingerprint and not sent again.
- **New ephemeral resource (Terraform 1.10+):** `pantechdynamics_certificate_export`, the recommended way to export an `exportable` certificate: its PEMs and private key are available during the run, for write-only arguments and provider blocks, and **never reach the plan or state**. Every export emails the organization's owners and admins, so each run that opens it sends one.
- **New data sources:** `pantechdynamics_certificate` (by id, or by one of its names) and `pantechdynamics_certificate_export` for Terraform older than 1.10 (prefer the ephemeral resource: with the data source **the key is kept in state, and every plan and refresh exports again, emailing the owners and admins each time**).
- `pantechdynamics_load_balancer`: **HTTPS listeners** on appliance load balancers. New `protocol` (`tcp`, the default, or `https`; changing it replaces the load balancer), `certificate_id` (a Certificate Manager certificate, required for https), `tls_policy` (`modern` default, or `tls13`) and `redirect_http` (port 80 answers a 301 to HTTPS), the last three in place; read-only `certificate_fingerprint_sha256`, the certificate it serves now. `private_port` defaults to 80 for https. Refused at plan time: https on a `vpc_native` load balancer, https without `certificate_id`, TLS settings on a tcp listener, `redirect_http` with `public_port = 80`, and an appliance's reserved ports 8404 and 8405. The `pantechdynamics_load_balancer` data source reports the new attributes.
- `pantechdynamics_dns_zone`: a zone has two name servers on Pantech's own name servers; the first 5 live zones are free and the plan warns with the monthly price for a zone beyond them (`GET /dns/zones/quote`). A `provider_limit` failure is explained (for example no free name-server pair).
- `pantechdynamics_domain`: **.ng domains** (.ng, com.ng, org.ng, net.ng, name.ng, mobi.ng, i.ng): `privacy = false` is refused at plan time (the .ng registry hides every registrant's contact details), a .ng contact needs `state` and `postal_code`, and a name.ng registrant must be a person. **When credit does not cover an order**, it waits for a card payment: Terraform cannot pay by card, so the apply stops with the order's payment link and keeps nothing in state; pay, apply again, and the domain is taken into state without a second order. The plan's price warning says prices are before VAT. `pantechdynamics_domain_tlds` reports `privacy_always_on`.

BUG FIXES:

- `pantechdynamics_dns_record`: a record set in a zone that is not active yet (awaiting delegation) stays pending until the zone is, by design. Create and update now end their wait at once with a warning and keep the record, instead of waiting out the timeout and failing.

## 0.6.0 (2026-11-06)

FEATURES:

- `pantechdynamics_kubernetes_cluster`: changing `node_plan` resizes an appliance cluster's control node and default workers in place, one node at a time (each worker is drained, each node restarts and the next waits until it is Ready); the update waits until every node runs the new plan, which is when billing moves to it. A plan with a smaller disk works too: the nodes take its vCPU and memory and keep the disk they have, shown in `node.disk_gb`. A cluster of another kind is still replaced. After an import, setting `node_plan` still changes nothing.
- `pantechdynamics_kubernetes_cluster`: new read-only `node_health_reason`, set with `node_health = "degraded"` when the cluster itself is the cause: its `pod_cidr` or `service_cidr` overlaps the network its nodes are on (possible only for a cluster created before such ranges were refused). The fix is a new cluster.
- `pantechdynamics_kubernetes_cluster`: new read-only `node_health` (`healthy`, `degraded` or `unknown`; null while the cluster is not running), `ready_nodes` and `nodes_checked_at`, what Kubernetes last reported of the nodes. A cluster with a NotReady node still reports `observed_state = "running"`; `node_health` shows it.

BREAKING CHANGES:

- `pantechdynamics_kubernetes_cluster`: changing `cni_plugin`, `pod_cidr` or `service_cidr` now **replaces** the cluster. The platform fixes the pod network of a cluster when it is created and refuses the change (`KUBERNETES_NETWORK_NOT_CHANGEABLE`); the plan said "update in-place" before. Left unset, `pod_cidr` and `service_cidr` are now chosen clear of the cluster's VPC network and subnet, and a range that overlaps them is refused at create with `KUBERNETES_POD_CIDR_OVERLAP` or `KUBERNETES_SERVICE_CIDR_OVERLAP` on that attribute. Existing clusters keep the ranges in their state.

BUG FIXES:

- Waiting for an operation now rides out short outages (`429`, `502`, `503`, `504` and network errors) until the resource's timeout, instead of failing the apply on the first one. A wait that times out during one reports it.
- `pantechdynamics_kubernetes_cluster`: a change to `endpoint_access = "public"` or `"dual"` now finishes only once `public_ip` and `public_port` are set. `kube_config` is downloaded again whenever `endpoint`, `public_ip` or `public_port` changes, so it no longer points kubectl at an old address.
- Waiting for an operation now waits as long as the API's `Retry-After` asks (up to 30 seconds) before its next check, instead of polling again after 2 seconds. The wait still ends at the resource's timeout.
- `pantechdynamics_kubernetes_cluster`: changing `kubernetes_version_id` on a cluster that keeps the version it was created with (its `available_upgrade_ids` is empty) now fails with `KUBERNETES_UPGRADE_NOT_AVAILABLE` and says to create a new cluster on that version.
- `pantechdynamics_subnet`: destroying a subnet right after the Kubernetes cluster in it now retries while the cluster's nodes are removed in the background (`SUBNET_HAS_KUBERNETES_CLUSTERS`), until the delete timeout, instead of failing at once.

## 0.5.1 (2026-10-22)

BUG FIXES:

- Errors on a specific attribute now include the API's `request_id`, to quote to support. On `pantechdynamics_instance`, errors about `subnet_id`, `network_id` and `encrypted` now point at that attribute instead of appearing as one general error.

## 0.5.0 (2026-10-22)

FEATURES:

- **New resource:** `pantechdynamics_webhook`, an https URL Pantech sends your organization's events to as signed JSON POSTs. `url` and `events` (an ordered list of event types, `<resource>.*` or `*`, each listed once) are required; `description` (default `""`) and `enabled` (default `true`) are optional. Every argument changes in place, and only the changed ones are sent. The signing secret is returned once, at create, and kept in state as the sensitive `secret`; it is null after an import, and rotating it is done in the console or the CLI, not by Terraform. Read-only `disabled_reason`, `failing_since`, `created_at` and `updated_at`. A webhook the platform disabled after three days of failed deliveries is enabled again by the next apply with `enabled = true`. Import by id (`whk_...`). At most 10 per organization, managed only with an owner's or admin's API key.
- **New data source:** `pantechdynamics_webhook_event_types`, every event type a webhook can subscribe to (`type`, `resource`, `description`).
- `pantechdynamics_instance`: **`encrypted` can now be set.** `true` creates the encrypted version of `image_slug` (refused with `ENCRYPTION_NOT_SUPPORTED` when the image has none available to you); naming an encrypted image directly still works too. The configured `image_slug` is kept even though the instance reports its encrypted variant's slug, so the next plan does not replace it. Changing `encrypted` replaces the instance. New read-only `deletion_protection`, also on the `pantechdynamics_instance` data source.
- `pantechdynamics_instance`: **`ssh_key_id` now changes in place** instead of replacing the instance (`POST /instances/{id}/change-ssh-key`). The instance restarts to take the new key, about two minutes of downtime; afterwards only the new key logs in, and keys added on the server by hand keep working. A stopped instance is started for the change and returned to its configured `power_state`. After an import, or when `ssh_key_id` is removed from the configuration, nothing is sent.

BREAKING CHANGES:

- `pantechdynamics_kubernetes_cluster`: a new cluster with no `endpoint_access` is now **private** (the API's default). It was public before. Existing clusters keep the value in their state, so nothing changes for them on the next apply. Set `endpoint_access = "public"` to create a public one.

BUG FIXES:

- `pantechdynamics_instance`: a create without `ssh_key_id` now fails at plan time with "ssh_key_id is required to create an instance", instead of reaching the API and failing there (it was answered `500 INTERNAL`; the API now answers `422` with `ssh_key_id` `REQUIRED`). Images have no password login, so a key is how you log in. Imported instances, which hold no `ssh_key_id`, are not affected.

## 0.4.0 (2026-10-20)

FEATURES:

- `pantechdynamics_load_balancer`: new `kind`, `vpc_native` (a VPC zone, as before) or `appliance` (a standard zone: a managed load balancer VM with its own public address, billed as that VM), and `zone_id`. An appliance takes `zone_id` and no `public_ip_id` or `subnet_id`, which are now optional; the combination is checked at plan time. Left out, `kind` is inferred from `subnet_id` (vpc_native) or `zone_id` alone (appliance). Changing either replaces the load balancer. The data source reports both.
- `pantechdynamics_kubernetes_cluster`: new `cni_plugin` (`flannel`, `wireguard` or `calico`), `pod_cidr` and `service_cidr`, set at create and changed in place by rebuilding the pod network; new `endpoint_access` (`public`, `private` or `dual`), set once the cluster runs and changed in place; new read-only `kind`. **`node_plan` now changes in place** (every node is moved to the new plan, one at a time) instead of replacing the cluster. The data source reports the new attributes.
- **New resource:** `pantechdynamics_kubernetes_node_pool`, a group of workers with its own plan, size or autoscaling range, labels and taints. Size changes in place; import as `<cluster_id>/<pool_id>`. Create waits until every worker has joined; read-only `status` and `observed_workers` (what is billed). A pool the platform cannot build (`status = "unavailable"`) fails the create.
- **New resource:** `pantechdynamics_kubernetes_addon`, which turns `metrics-server`, `csi-driver` (node-local volumes) or `ingress-controller` (ingress-nginx) on or off for a cluster; destroying it turns the add-on off. Import as `<cluster_id>/<name>`. Create and update wait until the cluster runs the add-on as asked (`status` `active` or `disabled`), failing on `unavailable`.

- `pantechdynamics_volume`: new `encrypted` (optional bool, default false, changing it replaces the volume) creates an encrypted volume, and new read-only `encryption_status` (`none`, `requested` or `encrypted`) says where it is. A new encrypted volume is `requested`: the disk is encrypted when the Pantech agent formats it inside the instance, and the platform sets `encrypted` only after confirming it. `encrypted` cannot be combined with `source_snapshot_id`. A platform that does not support encrypted volumes yet fails the create with a clear error instead of leaving a plain volume that Terraform believes is encrypted.
- `pantechdynamics_volume`: `storage_type` and the example now describe local volumes accurately: a local volume's disk is on one host and Pantech moves it to the instance's host on attach.

DOCUMENTATION & DIAGNOSTICS:

- Standardized schema descriptions, examples, and runtime diagnostics for snapshots, volumes, and disk offerings to present production-ready guidance, removing internal staging environment references.

## 0.3.0 (2026-10-11)

FEATURES:

- Encrypted instances. `pantechdynamics_images` and `pantechdynamics_image`: new read-only `encrypted` (true for an encrypted image, whose instance disk, snapshots and backups are encrypted at rest, each instance with its own key) and `encrypted_variant_of` (on an encrypted image, the slug of the plain image it pairs with, for example `ubuntu-24-04` for `ubuntu-24-04-encrypted`; null otherwise). Create an encrypted instance by setting `image_slug` to an encrypted image's slug. Encrypted images are listed only once encrypted VMs are enabled for your organization (on request); otherwise the slug is refused with `IMAGE_NOT_FOUND`. An older API that sends neither field reads as plain.
- `pantechdynamics_instance` resource and data source: new read-only `encrypted`, true for an instance made from an encrypted image.

## 0.2.0 (2026-10-08)

FEATURES:

- `pantechdynamics_public_ip`: `instance_id` is now optional for `static_nat` and changes in place. Leave it out to reserve an address without an instance; change it to move the same address to another instance (`POST /public-ips/{id}/attach`); remove it to detach the address and keep it (`POST /public-ips/{id}/detach`). The address and its id never change, and it is billed once while held, attached or not. The update waits for the operation (skipped when the API answers an empty `operation_id` because nothing changed), then until the address is in sync and points at the planned instance. New read-only `in_sync`, false while an attach or detach is applying, and an `update` timeout. `port_forwarding` and `load_balancer` addresses still refuse `instance_id` at plan time. `INSTANCE_ALREADY_HAS_PUBLIC_IP` (on create and attach), `PUBLIC_IP_NOT_STATIC_NAT` and `INVALID_RESOURCE_STATE` come with a hint, and `INSTANCE_NOT_IN_NETWORK` points at `instance_id`.
- `pantechdynamics_instance`: a delete refused with `INSTANCE_HAS_PUBLIC_IP` now says to detach the address (remove `instance_id` from the `pantechdynamics_public_ip`, keeping it) or release it.
- **New resource:** `pantechdynamics_load_balancer`, which spreads one TCP port of a `load_balancer` public IP across instances in one subnet of a VPC network. `name`, `algorithm` (`roundrobin`, `leastconn` or `source`) and the targets (`instance_ids`, the whole set) change in place with one `PATCH`; `public_ip_id`, `subnet_id`, `public_port`, `private_port` (defaults to `public_port`) and `cidr_list` (at most 20 IPv4 CIDRs, empty for any source) replace it. Create and update wait until the load balancer is active and every target change is applied. At most 50 targets. Supports import by id and `timeouts` (create, update, delete). `PUBLIC_IP_NOT_FOR_LOAD_BALANCER`, `PORT_IN_USE` and `LOAD_BALANCER_NOT_CHANGEABLE` refusals come with a hint.
- **New data source:** `pantechdynamics_load_balancer`, an id-or-name lookup of an existing load balancer.
- `pantechdynamics_public_ip`: `purpose` accepts `load_balancer` (no `instance_id`). Releasing an address that still carries load balancers (`PUBLIC_IP_HAS_LOAD_BALANCERS`) says to delete them first.
- `pantechdynamics_instance`: a delete refused with `INSTANCE_BEHIND_LOAD_BALANCER` says to remove the instance from its load balancers first.
- **New resource:** `pantechdynamics_kubernetes_cluster`, a managed Kubernetes cluster whose nodes are VMs of `node_plan` in your account. `workers` (1 to 10) changes in place by scaling, and `kubernetes_version_id` changes in place by upgrading to one of `available_upgrade_ids` (checked at plan time; never down). `name`, `zone_id`, `subnet_id`, `node_plan` and `control_nodes` (1, or 3 where offered) replace it. Create and update wait until the cluster is running and in sync; the admin kubeconfig is downloaded into the sensitive `kube_config` once it runs, and on a refresh only when the state holds none. Destroy stops the cluster at once; the platform destroys its nodes and volumes 12 hours later. Supports import by id and `timeouts` (create 60m, update 60m, delete 20m). `KUBERNETES_*` refusals and `INSUFFICIENT_CREDIT` come with a hint.
- `pantechdynamics_kubernetes_cluster`: new optional `autoscaling` (`enabled`, `min_workers` and `max_workers`, 1 to 10) turns on the cluster autoscaler, which moves the worker count within the range; credit and account limits are checked for `max_workers`, and the cluster starts at `min_workers`. Set either `workers` or an enabled `autoscaling`, not both: `workers` is now optional and computed, required (checked at plan time) only while autoscaling is off, and refused at plan time while it is on, because the autoscaler owns the count. The count the autoscaler chooses is read back into `workers` and never causes a diff; a plan that changes the cluster shows it as known after apply. Turning autoscaling off (removing it, or `enabled = false`) needs `workers` set, and is sent with it in one request.
- `pantechdynamics_kubernetes_cluster`: new optional `api_allowed_cidrs`, a set of at most 20 IPv4 CIDRs allowed to reach the API server (VPC zone only, so it needs `subnet_id`; both checked at plan time). Empty, the default, allows any address; removing it sends `[]`.
- `pantechdynamics_kubernetes_cluster`: `workers`, `autoscaling` and `api_allowed_cidrs` now change in place with one `PATCH` carrying only what changed (a version upgrade is still its own request, sent first), and the update waits until the cluster is running and in sync. New read-only `endpoint` (the API server URL, null until there is one) and `volume_storage_gb` (storage the workloads' persistent volume claims use, billed with the nodes' disks).
- `pantechdynamics_kubernetes_cluster`: `INVALID_KUBERNETES_AUTOSCALING`, `INVALID_API_ALLOWED_CIDRS` and `API_ALLOWED_CIDRS_VPC_ONLY` point at their attribute with a hint, and a create or scale that fails with `PROVISIONING_LIMIT_EXCEEDED` says which nodes count against the account limits (control nodes plus workers, or plus `max_workers`).
- `pantechdynamics_kubernetes_cluster` data source: new read-only `autoscaling`, `api_allowed_cidrs`, `endpoint` and `volume_storage_gb`.
- `pantechdynamics_public_ip`: a create refused with `PUBLIC_IP_LIMIT_EXCEEDED` (20 public IPs of any purpose per organization by default) or `STATIC_NAT_LIMIT_EXCEEDED` says to release an address or ask support to raise the limit.
- A deleted managed database that answers `404 DATABASE_NOT_FOUND` now counts as gone: a refresh removes it from state and a destroy finishes, instead of failing. The same holds for every other resource-specific 404 code in the API (`DATABASE_SNAPSHOT_NOT_FOUND`, `DATABASE_ORDER_NOT_FOUND`, `RECEIPT_NOT_FOUND`, alongside `RESOURCE_NOT_FOUND` and `SNAPSHOT_SCHEDULE_NOT_FOUND`).
- A Kubernetes cluster that answers `404 KUBERNETES_CLUSTER_NOT_FOUND`, as a deleted one does during its 12-hour retire window, now counts as gone: a refresh removes it from state and a destroy finishes at once, instead of failing.
- **New data source:** `pantechdynamics_kubernetes_versions`, the versions offered for new clusters (optionally in one `zone_id`) and the zones offering 3 control nodes (`ha_zone_ids`).
- **New data source:** `pantechdynamics_kubernetes_cluster`, an id-or-name lookup of an existing cluster's metadata. It does not expose the kubeconfig.
- `pantechdynamics_subnet`: a delete refused with `SUBNET_HAS_KUBERNETES_CLUSTERS` says to delete the clusters in it first.

## 0.1.0 (2026-10-07)

FEATURES:

- **New resource:** `pantechdynamics_database`, a managed PostgreSQL, MySQL or MariaDB database. Create pays for the order first and then waits for provisioning, like an instance. Access rules (the whole CIDR allow-list), attached security groups (`security_group_ids`, with the read-only `effective_access_rules` and `ignored_security_group_rules`) and the power state (`desired_state`) change in place. The admin password is the write-only argument `password_wo` (Terraform 1.11 or later), so it is never stored in plan or state; changing `password_wo_version` sets a new one. Supports import and `timeouts`.
- **New resource:** `pantechdynamics_database_snapshot`, a crash-consistent snapshot of a managed database's data disk. It is created and deleted (any change replaces it), waits for the snapshot to become active, and is imported as `<database_id>/<snapshot_id>`. It outlives its database and stays billed until deleted.
- `pantechdynamics_database`: new `storage_gb` (optional, computed) sets the data disk size at create; increasing it grows the disk in place (`POST /databases/{id}/resize-storage`, online, starting a stopped database for it and stopping it again). A smaller value is an error at plan time, and never replaces the database. A resize in flight is reported as its target size and waited for instead of being sent again.
- `pantechdynamics_instance`: new `private_network` (optional, computed bool) attaches or detaches the interface on the zone's private database network in place, and the read-only `private_network_ip` is its address, to allow on a database as a `/32`. When the security group lets in the private range the API's `SECURITY_GROUP_ALLOWS_PRIVATE_NETWORK` message, which names the rules to narrow, is shown with a hint, on `private_network` for an attach and on `security_group_id` for a group change. It is refused at plan time on an instance in a subnet.
- **New data sources:** `pantechdynamics_database_engines` (engines, version lines and their zones), and the id-or-name lookups `pantechdynamics_security_group`, `pantechdynamics_ssh_key`, `pantechdynamics_instance` and `pantechdynamics_network`.
- `pantechdynamics_public_ip`: new read-only `network_name` and `instance_name`.
- `pantechdynamics_database_engines`: new read-only `storage` on each engine, one entry per zone with `zone_id`, `min_gb`, `min_is_plan_disk`, `max_gb`, `step_gb`, `price_per_gb_month_minor` and `currency` (both null when unpriced): the limits and price for `storage_gb`.
- `pantechdynamics_regions` and `pantechdynamics_region`: new read-only `private_network_cidr` on each placement, the zone's private database network range (null where there is none, and always for `vpc`).
- A failed operation whose failure code is one of the `PROVISIONING_*` codes now adds what to do next (choose another plan or region, apply again later, delete unused resources, or contact support with the operation id).
- Database and instance orders that failed with `payment_expired` (not paid within one hour) or, for a database, `organization_deleted` (cancelled because the organization was deleted; any payment returned to credit) say so in the error.

BUG FIXES:

- A `422` error no longer lists every invalid field twice: the API now builds its `detail` from the field errors, so the provider prints the title and the field list instead.
- `pantechdynamics_database` descriptions now match the API's rules exactly: every reserved `admin_username`, `access_rules` host bits and the 1024-range limit shared with `security_group_ids`, `storage_gb`'s zone minimum, and the one-hour payment window.

- `pantechdynamics_public_ip`: `zone` was always empty, because the API field is `zone`, not `zone_id`.
- Firewall rules and port forwarding rules are read with their single-rule endpoints instead of searching the whole list, and every list (including plans, images, regions and disk offerings) now follows `next_cursor`, so a paginated list can no longer be cut short or fail.
- Rename, stop and resize of instances, resize and delete of volumes, and delete of snapshots are now retried on gateway errors with the same `Idempotency-Key`, which the API replays. SSH key create and delete still never retry, because the API does not replay them.
- Documentation, examples and errors now give the production base URL as `https://api.pantechdynamics.com/public/v1`, and a `GATEWAY_NO_ROUTE` error says to check the `/public/v1` prefix.
