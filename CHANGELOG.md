## 0.33.0 (December 11th, 2026)

- generate: set `list_id` on `cloudflare_list_item` to the parent list ID passed with `--resource-id`. It was set to each item's own ID, so the generated configuration referenced a list that does not exist. `list_id` forces replacement in provider v5, so regenerate any `cloudflare_list_item` configuration produced by an earlier version. ([#1004](https://github.com/cloudflare/cf-terraforming/pull/1004), fixes [#1000](https://github.com/cloudflare/cf-terraforming/issues/1000))
- generate/import: fetch every item in a list for `cloudflare_list_item`. The list items endpoint uses cursor pagination, which was not followed, so only the first 25 items were exported. ([#1024](https://github.com/cloudflare/cf-terraforming/pull/1024), fixes [#926](https://github.com/cloudflare/cf-terraforming/issues/926))
- import: emit `cloudflare_list_item` import IDs as `<account_id>/<list_id>/<item_id>`, the format the provider expects. The previous IDs contained unresolved placeholders such as `{account_identifier}` and could not be imported. ([#1024](https://github.com/cloudflare/cf-terraforming/pull/1024))

## 0.32.0 (December 10th, 2026)

- generate: add v5 support for `cloudflare_universal_ssl_setting`. ([#1013](https://github.com/cloudflare/cf-terraforming/pull/1013))
- generate/import: export only `advanced` certificate packs for `cloudflare_certificate_pack`. Cloudflare-created `universal` and `total_tls` packs failed `terraform validate`; they are now skipped with a log message pointing to `cloudflare_universal_ssl_setting` and `cloudflare_total_tls`. ([#1012](https://github.com/cloudflare/cf-terraforming/pull/1012))
- generate: stop mapping `cloudflare_registrar_domain`, `cloudflare_workers_for_platforms_script_secret`, `cloudflare_zero_trust_gateway_categories` and `cloudflare_zero_trust_gateway_app_types` under provider v5. The provider has no such resources, so `generate` failed after fetching them; it now warns that the type is unsupported. ([#1021](https://github.com/cloudflare/cf-terraforming/pull/1021), fixes [#1017](https://github.com/cloudflare/cf-terraforming/issues/1017))
- generate: don't write `zone_id` on `cloudflare_origin_ca_certificate`. Provider v5.29.0 added it as an optional attribute that forces replacement, so exported certificates planned a replace on the first run. ([#1014](https://github.com/cloudflare/cf-terraforming/pull/1014))
- generate/import: save the downloaded Terraform binary as `terraform.exe` on Windows so it can be executed. ([#1015](https://github.com/cloudflare/cf-terraforming/pull/1015))
- deps: build with Go 1.27.5 (CVE-2026-97054) and bump `golang.org/x/crypto`, `x/net` and `x/text` to fixed versions. ([#1019](https://github.com/cloudflare/cf-terraforming/pull/1019), [#1018](https://github.com/cloudflare/cf-terraforming/pull/1018))
- deps: bump direct Go dependencies, including `cloudflare-go` v0.119.0 and `cloudflare-go/v4` v4.6.0. ([#1022](https://github.com/cloudflare/cf-terraforming/pull/1022), [#962](https://github.com/cloudflare/cf-terraforming/pull/962), [#963](https://github.com/cloudflare/cf-terraforming/pull/963), [#975](https://github.com/cloudflare/cf-terraforming/pull/975))
- docs: update README examples to use provider v5 resource types and attributes. ([#1002](https://github.com/cloudflare/cf-terraforming/pull/1002), fixes [#1001](https://github.com/cloudflare/cf-terraforming/issues/1001))

## 0.31.0 (November 10th, 2026)

- import: fix `cloudflare_ruleset` address mismatch with `generate` — under provider v5 the managed-ruleset filter was unreachable, causing `import` to emit blocks for read-only Cloudflare-managed rulesets; independently, `import` never sorted rulesets before assigning the `_<n>` suffix while `generate` sorted by phase, so addresses diverged even when the set agreed. ([#1008](https://github.com/cloudflare/cf-terraforming/pull/1008), fixes [#938](https://github.com/cloudflare/cf-terraforming/issues/938), [#970](https://github.com/cloudflare/cf-terraforming/issues/970), [#985](https://github.com/cloudflare/cf-terraforming/issues/985))

## 0.30.0 (October 22nd, 2026)

- deps: build with Go 1.27.3, which distrusts a set of intermediate certificate authorities that have been revoked for CA compromise. The distrust list is compiled into the binary, so affected chains are rejected regardless of the host's system trust store.
- generate: emit `discovery_id` instead of `operation_id` for `cloudflare_api_shield_discovery_operation`, matching the attribute rename in provider v5.28.0. Generated configuration for this resource was rejected by `terraform validate` against provider v5.28.0 and later.
- generate: drop v5 support for `cloudflare_registrar_domain`. Provider v5.28.0 removed the resource, so there is no schema to generate against. v4 output is unaffected.

## 0.29.0 (September 1st, 2026)

- deps: bump `cloudflare-go` to v0.118.0 to preserve `content_converter` for `cloudflare_ruleset` `http_config_settings` `set_config` rules ([#995](https://github.com/cloudflare/cf-terraforming/pull/995), [#996](https://github.com/cloudflare/cf-terraforming/pull/996))
- deps: bump `cloudflare-go` to v0.117.0 to pick up `asset_name` support for `cloudflare_ruleset` `http_custom_errors` `serve_error` rules

## 0.6.0 (2021-12-14)

- generate: add support for nested map interfaces in request ([#332](https://github.com/cloudflare/cf-terraforming/pull/332))
- generate: add support for CLOUDFLARE_API_HOSTNAME ([#332](https://github.com/cloudflare/cf-terraforming/pull/332))

## 0.5.0 (2021-10-26)

- generate: add support for `cloudflare_ruleset` ([#305](https://github.com/cloudflare/cf-terraforming/issues/305))
- generate: don't export "universal" `cloudflare_certificate_pack` ([#306](https://github.com/cloudflare/cf-terraforming/issues/306))
- generate: don't export "mobile_redirect" `cloudflare_zone_settings_override` ([#320](https://github.com/cloudflare/cf-terraforming/issues/320))

## 0.4.0 (2021-09-01)

- generate: better validation that `--resource-type` is provided ([#302](https://github.com/cloudflare/cf-terraforming/issues/302))
- import: fix the `:id` parameter of `cloudflare_zone` ([#300](https://github.com/cloudflare/cf-terraforming/issues/300))
- generate: add the ability to export PTR DNS records for `cloudflare_record` ([#299](https://github.com/cloudflare/cf-terraforming/issues/299))
- generate: add support for `cloudflare_zone_settings_override` ([#298](https://github.com/cloudflare/cf-terraforming/issues/298))
- generate: add support for `cloudflare_rate_limit` ([#296](https://github.com/cloudflare/cf-terraforming/issues/296))
- generate: add support for `cloudflare_argo` ([#295](https://github.com/cloudflare/cf-terraforming/issues/295))
- deps: update github.com/spf13/cobra from 1.1.3 to 1.2.1 ([#277](https://github.com/cloudflare/cf-terraforming/issues/277))
- deps: update hashicorp/terraform-exec from 0.13.3 to 0.14.0 ([#274](https://github.com/cloudflare/cf-terraforming/issues/274))
- deps: update cloudflare/cloudflare-go from 0.17.0 to 0.21.0 ([#271](https://github.com/cloudflare/cf-terraforming/issues/271), [#283](https://github.com/cloudflare/cf-terraforming/issues/283), [#287](https://github.com/cloudflare/cf-terraforming/issues/287), [#293](https://github.com/cloudflare/cf-terraforming/issues/293))
- deps: update zclconf/go-cty from 1.8.3 to 1.8.4  ([#270](https://github.com/cloudflare/cf-terraforming/issues/270))
- deps: update spf13/viper from 1.7.1 to 1.9.1 ([#267](https://github.com/cloudflare/cf-terraforming/issues/249), [#273](https://github.com/cloudflare/cf-terraforming/issues/273), [#278](https://github.com/cloudflare/cf-terraforming/issues/278), [#290](https://github.com/cloudflare/cf-terraforming/issues/290))
- deps: update hashicorp/terraform-json to 0.12.0 ([#261](https://github.com/cloudflare/cf-terraforming/issues/261), [#272](https://github.com/cloudflare/cf-terraforming/issues/272))
- generate: remove `cloudflare_zone.status` from output
- generate: remap `cloudflare_load_balancer` `default_pool_ids` and `fallback_pool_id` to their schema values

## 0.3.0 (2021-05-20)

- docs: update Terraform registry documentation links (#255)
- generate: add support for page rules (#259)

## 0.2.0 (2021-04-28)

- generate: handle non-string values for IDs ([#249](https://github.com/cloudflare/cf-terraforming/issues/249))
- deps: bump zclconf/go-cty to 1.8.2 ([#247](https://github.com/cloudflare/cf-terraforming/issues/247))
- deps: update hashicorp/terraform-exec to 0.13.3 to address GPG revocation by HashiCorp ([HCSEC-2021-12](https://discuss.hashicorp.com/t/hcsec-2021-12-codecov-security-event-and-hashicorp-gpg-key-exposure/23512)) ([#250](https://github.com/cloudflare/cf-terraforming/issues/250))
- deps: add explicit dependency for hashicorp/go-getter ([#253](https://github.com/cloudflare/cf-terraforming/issues/253))

## 0.1.1 (2021-04-15)

- generate: remove `tfexec.LockTimeout` on init for Terraform 0.15 support

## 0.1.0 (2021-04-13)

- Revamped internals to support dynamic generation of resources.
