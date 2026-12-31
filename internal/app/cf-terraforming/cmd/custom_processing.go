package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	cfv0 "github.com/cloudflare/cloudflare-go"
	"github.com/cloudflare/cloudflare-go/v4"

	"github.com/sirupsen/logrus"

	"github.com/tidwall/gjson"
)

// `generate` and `import` must agree on two things for the import blocks they
// emit to be usable: *which* objects exist, and in *what order* they are
// enumerated. The generated resource address embeds the list position
// (`terraform_managed_resource_<id>_<n>`), so any disagreement on either point
// renames every resource after the first divergence and the import blocks end
// up pointing at addresses that `generate` never wrote.
//
// Both subcommands derive that set and that order independently, which is how
// they drifted apart. The helpers below are the single definition of both, so
// the two paths cannot disagree again without someone deleting a call site.
//
// Filters that run inside getAPIResponse (via processCustomCasesV5) are shared
// by both subcommands under provider v5 as well, for example
// keepOrderableCertificatePacks.

// stringAttr reads a string attribute from an unmarshalled API object,
// returning "" when the row is not an object or the key is absent or not a
// string.
func stringAttr(v interface{}, key string) string {
	obj, ok := v.(map[string]interface{})
	if !ok {
		return ""
	}
	s, _ := obj[key].(string)
	return s
}

// dropUnmanageableResources removes objects the API returns but the provider
// cannot manage, so that `import` enumerates the same set as `generate`.
//
// Cloudflare's managed rulesets (DDoS L7, Managed Rules, OWASP) are read-only.
// `generate` has excluded them since the v4 SDK path was written, and `import`
// has the same filter, but under provider v5 that filter sits in the legacy
// branch and is never reached: v5 returns early into getAPIResponse instead.
// The result is an import block for every managed ruleset, naming a resource
// address that `generate` never emitted.
//
// The test is a positive match on the managed kind rather than a negative match
// on every other kind, so a payload that omits `kind` keeps its rows instead of
// losing all of them. It fails open, not closed.
//
// Calling this on already-filtered data (the v4 path, which filters in its own
// switch) is a no-op, so it is safe on both provider versions.
func dropUnmanageableResources(response *[]interface{}, resourceType string) {
	if resourceType != "cloudflare_ruleset" {
		return
	}

	filtered := make([]interface{}, 0, len(*response))
	for _, r := range *response {
		kind := stringAttr(r, "kind")
		if kind == string(cfv0.RulesetKindManaged) {
			continue
		}
		if kind == "" {
			// Failing open means an unexpected payload keeps its rows, but a
			// managed ruleset that reaches here would be given an import
			// address that `generate` does not emit. Say so rather than
			// letting it pass silently.
			log.WithFields(logrus.Fields{
				"resource": resourceType,
				"id":       stringAttr(r, "id"),
			}).Warn(`ruleset has no usable "kind"; keeping it, but if it is Cloudflare-managed it cannot be imported and will not appear in generated configuration`)
		}
		filtered = append(filtered, r)
	}
	*response = filtered
}

// sortResourcesForStableNaming imposes a deterministic total order on the
// response so that both subcommands assign the same `_<n>` suffix to the same
// object.
//
// `generate` has always sorted rulesets by phase; `import` never sorted at all,
// so even where the two agreed on the set they disagreed on the numbering. Phase
// is kept as the primary key to preserve the existing `generate` output order,
// with the ruleset ID as a tiebreak: phase is not unique at account scope, and
// the previous sort.Slice is not stable, so `generate` was also capable of
// renaming its own resources between runs.
func sortResourcesForStableNaming(response *[]interface{}, resourceType string) {
	if resourceType != "cloudflare_ruleset" {
		return
	}

	sort.SliceStable(*response, func(i, j int) bool {
		a, b := (*response)[i], (*response)[j]
		if pa, pb := stringAttr(a, "phase"), stringAttr(b, "phase"); pa != pb {
			return pa < pb
		}
		return stringAttr(a, "id") < stringAttr(b, "id")
	})
}

// orderableCertificatePackType is the only certificate pack type that can be
// ordered through POST /zones/{zone_id}/ssl/certificate_packs/order, and so the
// only value the provider accepts for `cloudflare_certificate_pack.type` (v4
// and v5 alike).
//
// The list endpoint also returns packs Cloudflare creates on the zone's behalf,
// such as "universal" (Universal SSL, `cloudflare_universal_ssl_setting`) and
// "total_tls" (`cloudflare_total_tls`). Configuration generated for those fails
// `terraform validate`, and import blocks for them name resources Terraform
// cannot create.
const orderableCertificatePackType = "advanced"

// keepOrderableCertificatePacks removes certificate packs the provider cannot
// manage, keeping only the orderable type. Both `generate` and `import` reach
// this through getAPIResponse under provider v5, so they enumerate the same set.
//
// Each skipped pack is logged so that users can tell why a pack they can see in
// the dashboard is missing from the output.
func keepOrderableCertificatePacks(response *[]interface{}) {
	filtered := make([]interface{}, 0, len(*response))
	for _, r := range *response {
		packType := stringAttr(r, "type")
		if packType == orderableCertificatePackType {
			filtered = append(filtered, r)
			continue
		}
		log.WithFields(logrus.Fields{
			"resource": "cloudflare_certificate_pack",
			"id":       stringAttr(r, "id"),
			"type":     packType,
		}).Info(`skipping certificate pack: only "advanced" packs can be managed as cloudflare_certificate_pack; ` +
			`manage Universal SSL and Total TLS with cloudflare_universal_ssl_setting and cloudflare_total_tls`)
	}
	*response = filtered
}

func processCustomCasesV5(response *[]interface{}, resourceType string, pathParam string) {
	resourceCount := len(*response)
	switch resourceType {
	case "cloudflare_logpush_job":
		// v5 defaults to high and warns when frequency is configured. Keep
		// low because omitting it would change an existing job on apply.
		for _, raw := range *response {
			if job, ok := raw.(map[string]interface{}); ok && job["frequency"] == "high" {
				delete(job, "frequency")
			}
		}
	case "cloudflare_managed_transforms":
		// remap email and role_ids into the right structure and remove policies
		for i := 0; i < resourceCount; i++ {
			for j := range (*response)[i].(map[string]interface{})["managed_request_headers"].([]interface{}) {
				delete((*response)[i].(map[string]interface{})["managed_request_headers"].([]interface{})[j].(map[string]interface{}), "has_conflict")
			}
			for j := range (*response)[i].(map[string]interface{})["managed_response_headers"].([]interface{}) {
				delete((*response)[i].(map[string]interface{})["managed_response_headers"].([]interface{})[j].(map[string]interface{}), "has_conflict")
			}
		}
	case "cloudflare_certificate_pack":
		keepOrderableCertificatePacks(response)
	case "cloudflare_r2_bucket":
		denestResponses(response, resourceCount, "buckets")
	case "cloudflare_account_member":
		// remap email and role_ids into the right structure and remove policies
		for i := 0; i < resourceCount; i++ {
			delete((*response)[i].(map[string]interface{}), "policies")
			(*response)[i].(map[string]interface{})["email"] = (*response)[i].(map[string]interface{})["user"].(map[string]interface{})["email"]
			roleIDs := []string{}
			for _, role := range (*response)[i].(map[string]interface{})["roles"].([]interface{}) {
				roleIDs = append(roleIDs, role.(map[string]interface{})["id"].(string))
			}
			(*response)[i].(map[string]interface{})["roles"] = roleIDs
		}
	case "cloudflare_content_scanning_expression":
		// wrap the response in 'body' for tf
		for i := 0; i < resourceCount; i++ {
			payload := (*response)[i].(map[string]interface{})["payload"]
			(*response)[i].(map[string]interface{})["body"] = []interface{}{map[string]interface{}{
				"payload": payload,
			}}
			// provider v5.28.0 added a top-level 'payload' attribute to the
			// schema, so the original is no longer filtered out and would be
			// emitted alongside 'body'.
			delete((*response)[i].(map[string]interface{}), "payload")
		}
	case "cloudflare_zero_trust_device_default_profile_local_domain_fallback":
		// wrap the response in 'domains' for tf
		for i := 0; i < resourceCount; i++ {
			do := make(map[string]interface{})
			do["domains"] = []interface{}{(*response)[i]}
			(*response)[i] = do
		}
	case "cloudflare_zero_trust_dex_test":
		denestResponses(response, resourceCount, "dex_tests")
	case "cloudflare_zero_trust_gateway_settings":
		for i := 0; i < resourceCount; i++ {
			settings, ok := (*response)[i].(map[string]interface{})["settings"]
			if !ok {
				return
			}
			customCert, ok := settings.(map[string]interface{})["custom_certificate"]
			if ok {
				delete(customCert.(map[string]interface{}), "binding_status")
				delete(customCert.(map[string]interface{}), "expires_on")
				delete(customCert.(map[string]interface{}), "updated_at")
			}
			blockPage, ok := settings.(map[string]interface{})["block_page"]
			if ok && blockPage != nil {
				mode, ok := blockPage.(map[string]interface{})["mode"]
				if ok && mode.(string) == "" {
					delete(blockPage.(map[string]interface{}), "mode")
				}
			}
		}
	case "cloudflare_page_rule":
		for i := 0; i < resourceCount; i++ {
			(*response)[i].(map[string]interface{})["target"] = (*response)[i].(map[string]interface{})["targets"].([]interface{})[0].(map[string]interface{})["constraint"].(map[string]interface{})["value"]
			(*response)[i].(map[string]interface{})["actions"] = flattenAttrMap((*response)[i].(map[string]interface{})["actions"].([]interface{}))

			// Have to remap the cache_ttl_by_status to conform to Terraform's more human-friendly structure.
			if cache, ok := (*response)[i].(map[string]interface{})["actions"].(map[string]interface{})["cache_ttl_by_status"].(map[string]interface{}); ok {
				cacheTtlByStatus := []map[string]interface{}{}

				for codes, ttl := range cache {
					if ttl == "no-cache" {
						ttl = 0
					} else if ttl == "no-store" {
						ttl = -1
					}
					elem := map[string]interface{}{
						"codes": codes,
						"ttl":   ttl,
					}

					cacheTtlByStatus = append(cacheTtlByStatus, elem)
				}

				sort.SliceStable(cacheTtlByStatus, func(i int, j int) bool {
					return cacheTtlByStatus[i]["codes"].(string) < cacheTtlByStatus[j]["codes"].(string)
				})

				(*response)[i].(map[string]interface{})["actions"].(map[string]interface{})["cache_ttl_by_status"] = cacheTtlByStatus
			}

			// Remap cache_key_fields.query_string.include & .exclude wildcards (not in an array) to the appropriate "ignore" field value in Terraform.
			if c, ok := (*response)[i].(map[string]interface{})["actions"].(map[string]interface{})["cache_key_fields"].(map[string]interface{}); ok {
				if s, sok := c["query_string"].(map[string]interface{})["include"].(string); sok && s == "*" {
					(*response)[i].(map[string]interface{})["actions"].(map[string]interface{})["cache_key_fields"].(map[string]interface{})["query_string"].(map[string]interface{})["include"] = nil
					(*response)[i].(map[string]interface{})["actions"].(map[string]interface{})["cache_key_fields"].(map[string]interface{})["query_string"].(map[string]interface{})["ignore"] = false
				}
				if s, sok := c["query_string"].(map[string]interface{})["exclude"].(string); sok && s == "*" {
					(*response)[i].(map[string]interface{})["actions"].(map[string]interface{})["cache_key_fields"].(map[string]interface{})["query_string"].(map[string]interface{})["exclude"] = nil
					(*response)[i].(map[string]interface{})["actions"].(map[string]interface{})["cache_key_fields"].(map[string]interface{})["query_string"].(map[string]interface{})["ignore"] = true
				}
			}
		}
	case "cloudflare_zero_trust_access_short_lived_certificate":
		remapProperty(response, resourceCount, "id", "app_id")
	case "cloudflare_zone_setting":
		remapProperty(response, resourceCount, "id", "setting_id")
	case "cloudflare_hostname_tls_setting":
		addAttributeKeyValue(response, resourceCount, "setting_id", pathParam)
	case "cloudflare_r2_managed_domain":
		addAttributeKeyValue(response, resourceCount, "bucket_name", pathParam)
	case "cloudflare_r2_custom_domain":
		finalResponse := make([]interface{}, 0)
		r := *response
		for i := 0; i < resourceCount; i++ {
			domains := r[i].(map[string]interface{})["domains"]
			bucketObjects := make([]interface{}, len(domains.([]interface{})))
			for j := range domains.([]interface{}) {
				b := domains.([]interface{})[j]
				b.(map[string]interface{})["bucket_name"] = pathParam
				b.(map[string]interface{})["zone_id"] = b.(map[string]interface{})["zoneId"]
				bucketObjects[j] = b
			}
			finalResponse = append(finalResponse, bucketObjects...)
		}
		*response = make([]interface{}, len(finalResponse))
		for i := range finalResponse {
			(*response)[i] = finalResponse[i]
		}
	case "cloudflare_pages_domain":
		addAttributeKeyValue(response, resourceCount, "project_name", pathParam)
	case "cloudflare_list_item":
		addAttributeKeyValue(response, resourceCount, "list_id", pathParam)
	case "cloudflare_api_shield_schema":
		remapProperty(response, resourceCount, "source", "file")
	case "cloudflare_api_shield_discovery_operation":
		remapProperty(response, resourceCount, "id", "discovery_id")
	case "cloudflare_zero_trust_dlp_predefined_profile":
		addAttributeKeyValue(response, resourceCount, "profile_id", pathParam)
	case "cloudflare_zero_trust_access_identity_provider":
		for i := 0; i < resourceCount; i++ {
			cfg, ok := (*response)[i].(map[string]interface{})["config"]
			if ok {
				delete(cfg.(map[string]interface{}), "redirect_url")
			}
			scimCFG, ok := (*response)[i].(map[string]interface{})["scim_config"]
			if ok {
				delete(scimCFG.(map[string]interface{}), "scim_base_url")
			}
		}
	case "cloudflare_zero_trust_access_custom_page":
		// fetch each object one by one to get 'custom_html' field.
		endpointFMT := resourceToEndpoint[resourceType]["get"]
		placeholderReplacer := strings.NewReplacer("{account_id}", accountID)
		endpointFMT = placeholderReplacer.Replace(endpointFMT)
		for i := 0; i < resourceCount; i++ {
			uid, ok := (*response)[i].(map[string]interface{})["uid"]
			if !ok {
				continue
			}
			endpoint := strings.Replace(endpointFMT, "{custom_page_id}", uid.(string), 1)
			result := new(http.Response)
			err := api.Get(context.Background(), endpoint, nil, &result)
			if err != nil {
				var apierr *cloudflare.Error
				if errors.As(err, &apierr) {
					if apierr.StatusCode == http.StatusNotFound {
						log.WithFields(logrus.Fields{
							"resource": resourceType,
							"endpoint": endpoint,
						}).Debug("no resources found")
					}
				}
				log.Fatalf("failed to fetch API endpoint: %s", err)
			}
			body, err := io.ReadAll(result.Body)
			if err != nil {
				log.Fatalln(err)
			}
			value := gjson.Get(string(body), "result")
			if value.Type == gjson.Null {
				log.WithFields(logrus.Fields{
					"resource": resourceType,
					"endpoint": endpoint,
				}).Debug("no result found")
				continue
			}
			customHTML := gjson.Get(value.Raw, "custom_html")
			if value.Type == gjson.Null {
				continue
			}
			(*response)[i].(map[string]interface{})["custom_html"] = customHTML.String()
		}
	case "cloudflare_web_analytics_rule":
		finalResponse := make([]interface{}, 0)
		r := *response
		for i := 0; i < resourceCount; i++ {
			rules := r[i].(map[string]interface{})["rules"]
			ruleObjects := make([]interface{}, len(rules.([]interface{})))
			for j := range rules.([]interface{}) {
				b := rules.([]interface{})[j]
				b.(map[string]interface{})["ruleset_id"] = pathParam
				ruleObjects[j] = b
			}
			finalResponse = append(finalResponse, ruleObjects...)
		}
		*response = make([]interface{}, len(finalResponse))
		for i := range finalResponse {
			(*response)[i] = finalResponse[i]
		}
	case "cloudflare_waiting_room_event":
		addAttributeKeyValue(response, resourceCount, "waiting_room_id", pathParam)
	case "cloudflare_waiting_room_rules":
		*response = []interface{}{
			map[string]interface{}{
				"waiting_room_id": pathParam,
				"rules":           *response,
			},
		}
	case "cloudflare_keyless_certificate":
		addAttributeKeyValue(response, resourceCount, "certificate", "-----INSERT CERTIFICATE-----")
	case "cloudflare_stream_watermark":
		addAttributeKeyValue(response, resourceCount, "file", `REPLACE with filebase64("path-to-file")`)
	case "cloudflare_authenticated_origin_pulls_certificate":
		addAttributeKeyValue(response, resourceCount, "private_key", "-----INSERT PRIVATE KEY-----")
	case "cloudflare_zero_trust_access_mtls_certificate":
		addAttributeKeyValue(response, resourceCount, "certificate", "-----INSERT CERTIFICATE-----")
	case "cloudflare_zero_trust_access_mtls_hostname_settings":
		*response = []interface{}{
			map[string]interface{}{
				"settings": *response,
			},
		}
	case "cloudflare_workers_script_subdomain":
		addAttributeKeyValue(response, resourceCount, "script_name", pathParam)
	case "cloudflare_workers_deployment":
		finalResponse := make([]interface{}, 0)
		r := *response
		for i := 0; i < resourceCount; i++ {
			deployments := r[i].(map[string]interface{})["deployments"]
			deploymentObjects := make([]interface{}, len(deployments.([]interface{})))
			for j := range deployments.([]interface{}) {
				d := deployments.([]interface{})[j]
				d.(map[string]interface{})["script_name"] = pathParam
				deploymentObjects[j] = d
			}
			finalResponse = append(finalResponse, deploymentObjects...)
		}
		*response = make([]interface{}, len(finalResponse))
		for i := range finalResponse {
			(*response)[i] = finalResponse[i]
		}
	case "cloudflare_workers_cron_trigger":
		for i := 0; i < resourceCount; i++ {
			(*response)[i].(map[string]interface{})["script_name"] = pathParam
			schedules, ok := (*response)[i].(map[string]interface{})["schedules"]
			if !ok {
				continue
			}
			for j := range schedules.([]interface{}) {
				delete(schedules.([]interface{})[j].(map[string]interface{}), "created_on")
				delete(schedules.([]interface{})[j].(map[string]interface{}), "modified_on")
			}
		}
	case "cloudflare_authenticated_origin_pulls":
		for i := 0; i < resourceCount; i++ {
			hName := (*response)[i].(map[string]interface{})["hostname"]
			cID := (*response)[i].(map[string]interface{})["cert_id"]
			enabled := (*response)[i].(map[string]interface{})["enabled"]
			(*response)[i].(map[string]interface{})["config"] = []interface{}{
				map[string]interface{}{
					"hostname": hName,
					"cert_id":  cID,
					"enabled":  enabled,
				},
			}
		}
	case "cloudflare_magic_wan_static_route":
		denestResponses(response, resourceCount, "routes")
	case "cloudflare_ruleset":
		ruleHeaders := map[string][]map[string]interface{}{}
		for i, ruleset := range *response {
			if ruleset.(map[string]interface{})["rules"] != nil {
				for j, rule := range ruleset.(map[string]interface{})["rules"].([]interface{}) {
					ID := rule.(map[string]interface{})["id"]
					if ID != nil {
						headers, exists := ruleHeaders[ID.(string)]
						if exists {
							(*response)[i].(map[string]interface{})["rules"].([]interface{})[j].(map[string]interface{})["action_parameters"].(map[string]interface{})["headers"] = headers
						}
					}
				}
			}
		}

		// log custom fields specific transformation fields
		logCustomFieldsTransform := []string{"cookie_fields", "request_fields", "response_fields"}

		for i := 0; i < resourceCount; i++ {
			rules := (*response)[i].(map[string]interface{})["rules"]
			if rules != nil {
				for ruleCounter := range rules.([]interface{}) {
					// should the `ref` be the default `id`, don't output it
					// as we don't need to track a computed default.
					id := rules.([]interface{})[ruleCounter].(map[string]interface{})["id"]
					ref := rules.([]interface{})[ruleCounter].(map[string]interface{})["ref"]
					if id == ref {
						rules.([]interface{})[ruleCounter].(map[string]interface{})["ref"] = nil
					}

					actionParams := rules.([]interface{})[ruleCounter].(map[string]interface{})["action_parameters"]
					if actionParams != nil {
						// check for log custom fields that need to be transformed
						for _, logCustomFields := range logCustomFieldsTransform {
							// check if the field exists and make sure it has at least one element
							if actionParams.(map[string]interface{})[logCustomFields] != nil && len(actionParams.(map[string]interface{})[logCustomFields].([]interface{})) > 0 {
								// Create a new list to store the data in.
								var newLogCustomFields []interface{}
								// iterate over each of the keys and add them to a generic list
								for logCustomFieldsCounter := range actionParams.(map[string]interface{})[logCustomFields].([]interface{}) {
									newLogCustomFields = append(newLogCustomFields, map[string]interface{}{"name": actionParams.(map[string]interface{})[logCustomFields].([]interface{})[logCustomFieldsCounter].(map[string]interface{})["name"]})
								}
								actionParams.(map[string]interface{})[logCustomFields] = newLogCustomFields
							}
						}

						// check if our ruleset is of action 'skip'
						if rules.([]interface{})[ruleCounter].(map[string]interface{})["action"] == "skip" && (*response)[i].(map[string]interface{})["phase"] != "http_request_firewall_managed" {
							for rule := range actionParams.(map[string]interface{}) {
								// "rules" is the only map[string][]string we need to remap. The others are all []string and are handled naturally.
								if rule == "rules" {
									for key, value := range actionParams.(map[string]interface{})[rule].(map[string]interface{}) {
										var rulesList []string
										for _, val := range value.([]interface{}) {
											rulesList = append(rulesList, val.(string))
										}
										actionParams.(map[string]interface{})[rule].(map[string]interface{})[key] = strings.Join(rulesList, ",")
									}
								}
							}
						}

						// Convert empty rules map to rulesets list
						// When action_parameters.rules is a map with all empty arrays,
						// convert it to action_parameters.rulesets (a list of the map keys)
						if rulesField, hasRules := actionParams.(map[string]interface{})["rules"]; hasRules {
							if rulesMap, isMap := rulesField.(map[string]interface{}); isMap {
								allEmpty := true
								var rulesetIds []string

								// Check if all values are empty arrays
								for key, value := range rulesMap {
									rulesetIds = append(rulesetIds, key)
									if valueArray, ok := value.([]interface{}); ok {
										if len(valueArray) > 0 {
											allEmpty = false
											break
										}
									} else {
										// If value is not an array, don't convert
										allEmpty = false
										break
									}
								}

								// If all arrays are empty, convert to rulesets
								if allEmpty && len(rulesetIds) > 0 {
									// Sort for deterministic output
									sort.Strings(rulesetIds)
									// Convert to []interface{} for consistency
									var rulesetsInterface []interface{}
									for _, id := range rulesetIds {
										rulesetsInterface = append(rulesetsInterface, id)
									}
									actionParams.(map[string]interface{})["rulesets"] = rulesetsInterface
									delete(actionParams.(map[string]interface{}), "rules")
								}
							}
						}

						// Cache Rules transformation
						if (*response)[i].(map[string]interface{})["phase"] == "http_request_cache_settings" {
							if ck, ok := rules.([]interface{})[ruleCounter].(map[string]interface{})["action_parameters"].(map[string]interface{})["cache_key"]; ok {
								if c, cok := ck.(map[string]interface{})["custom_key"]; cok {
									if qs, qok := c.(map[string]interface{})["query_string"]; qok {
										if s, sok := qs.(map[string]interface{})["include"]; sok && s == "*" {
											rules.([]interface{})[ruleCounter].(map[string]interface{})["action_parameters"].(map[string]interface{})["cache_key"].(map[string]interface{})["custom_key"].(map[string]interface{})["query_string"].(map[string]interface{})["include"] = map[string]interface{}{"list": []string{"*"}}
										}
										if s, sok := qs.(map[string]interface{})["exclude"]; sok && s == "*" {
											rules.([]interface{})[ruleCounter].(map[string]interface{})["action_parameters"].(map[string]interface{})["cache_key"].(map[string]interface{})["custom_key"].(map[string]interface{})["query_string"].(map[string]interface{})["exclude"] = map[string]interface{}{"list": []string{"*"}}
										}
									}
								}
							}
						}
					}
				}
			}
		}
	case "cloudflare_dns_record":
		for i := 0; i < resourceCount; i++ {
			if _, hasData := (*response)[i].(map[string]interface{})["data"]; hasData {
				delete((*response)[i].(map[string]interface{}), "content")
			}
		}
	case "cloudflare_web_analytics_site":
		for i := 0; i < resourceCount; i++ {
			if rs, hasRuleSet := (*response)[i].(map[string]interface{})["ruleset"]; hasRuleSet {
				if enabled, ok := rs.(map[string]interface{})["enabled"]; ok {
					(*response)[i].(map[string]interface{})["enabled"] = enabled
				}
				if zoneTag, ok := rs.(map[string]interface{})["zone_tag"]; ok {
					(*response)[i].(map[string]interface{})["zone_tag"] = zoneTag
				}
				if lite, ok := rs.(map[string]interface{})["lite"]; ok {
					(*response)[i].(map[string]interface{})["lite"] = lite
				}
			}
		}
	case "cloudflare_snippet_rules":
		// Transform the array of snippet rule objects into a single resource with a 'rules' array
		// The API returns multiple snippet rules, but Terraform expects them wrapped in a 'rules' array
		rules := make([]interface{}, 0, resourceCount)
		for i := 0; i < resourceCount; i++ {
			rule := (*response)[i].(map[string]interface{})
			// Extract only the fields we need for Terraform
			transformedRule := map[string]interface{}{
				"expression":   rule["expression"],
				"snippet_name": rule["snippet_name"],
				"description":  rule["description"],
				"enabled":      rule["enabled"],
			}
			rules = append(rules, transformedRule)
		}
		// Replace the response with a single object containing the rules array
		*response = []interface{}{
			map[string]interface{}{
				"rules": rules,
			},
		}
	case "cloudflare_snippets":
		// Transform main_module field into metadata block
		for i := 0; i < resourceCount; i++ {
			snippet := (*response)[i].(map[string]interface{})
			if mainModule, ok := snippet["main_module"]; ok {
				// Create metadata object with main_module
				snippet["metadata"] = map[string]interface{}{
					"main_module": mainModule,
				}
				// Remove main_module from top level since it's now in metadata
				delete(snippet, "main_module")
			}
		}
	}
}

func unMarshallJSONStructData(modifiedJSONString string) ([]interface{}, error) {
	var data interface{}
	err := json.Unmarshal([]byte(modifiedJSONString), &data)
	if err != nil {
		return nil, err
	}
	if dataSlice, ok := data.([]interface{}); ok {
		return dataSlice, nil
	}
	return []interface{}{data}, nil
}

func getAPIResponse(resourceType string, pathParams []string, endpoints ...string) ([]interface{}, error) {
	var allResults []interface{}
	var result *http.Response

	for i, baseEndpoint := range endpoints {
		page := 1
		totalPages := 1
		cursor := ""
		param := ""
		if len(pathParams) > 0 {
			param = pathParams[i]
		}

		for {
			var endpoint string
			switch {
			case cursor != "":
				endpoint = appendQueryParam(baseEndpoint, "cursor", cursor)
			case page > 1:
				endpoint = appendQueryParam(baseEndpoint, "page", strconv.Itoa(page))
			default:
				// no pagination param for the first request
				endpoint = baseEndpoint
			}

			err := api.Get(context.Background(), endpoint, nil, &result)
			if err != nil {
				var apierr *cloudflare.Error
				if errors.As(err, &apierr) && apierr.StatusCode == http.StatusNotFound {
					log.WithFields(logrus.Fields{
						"resource": resourceType,
						"endpoint": endpoint,
					}).Debug("no resources found")
					return nil, err
				}
				log.Fatalf("failed to fetch API endpoint: %s", err)
			}

			body, err := io.ReadAll(result.Body)
			if err != nil {
				log.Fatalln(err)
			}

			resultVal := gjson.Get(string(body), "result")
			if resultVal.Type == gjson.Null {
				log.WithFields(logrus.Fields{
					"resource": resourceType,
					"endpoint": endpoint,
				}).Debug("no result found")
				return nil, errors.New("no result found")
			}

			modifiedJSON := modifyResponsePayload(resourceType, resultVal)
			jsonStructData, err := unMarshallJSONStructData(modifiedJSON)
			if err != nil {
				log.Fatalf("failed to unmarshal result: %s", err)
			}

			processCustomCasesV5(&jsonStructData, resourceType, param)
			allResults = append(allResults, jsonStructData...)

			// Cursor-paginated endpoints (for example, list items) return
			// `result_info.cursors.after` instead of `result_info.total_pages`.
			// Follow the cursor until the API stops returning one. The
			// comparison against the current cursor guards against a server
			// that echoes the same cursor back.
			if after := gjson.Get(string(body), "result_info.cursors.after").String(); after != "" && after != cursor {
				cursor = after
				continue
			}
			if cursor != "" {
				break
			}

			if page == 1 {
				totalPagesVal := gjson.Get(string(body), "result_info.total_pages")
				if totalPagesVal.Exists() {
					totalPages = int(totalPagesVal.Int())
				}
			}

			if page >= totalPages {
				break
			}
			page++
		}
	}
	return allResults, nil
}

// appendQueryParam adds a query parameter to an endpoint that may already
// contain a query string.
func appendQueryParam(endpoint, key, value string) string {
	sep := "?"
	if strings.Contains(endpoint, "?") {
		sep = "&"
	}
	return endpoint + sep + key + "=" + url.QueryEscape(value)
}

func isSupportedPathParam(resources []string, rType string) bool {
	_, ok := settingsMap[rType]
	if !ok {
		return false
	}
	return slices.Contains(resources, rType)
}

func replacePathParams(params []string, endpoint string, rType string) []string {
	endpoints := make([]string, 0)
	var placeholder string
	switch rType {
	case "cloudflare_zone_setting", "cloudflare_hostname_tls_setting":
		placeholder = "{setting_id}"
	case "cloudflare_waiting_room_event":
		placeholder = "{waiting_room_id}"
	case "cloudflare_r2_managed_domain", "cloudflare_r2_custom_domain":
		placeholder = "{bucket_name}"
	case "cloudflare_pages_domain":
		placeholder = "{project_name}"
	case "cloudflare_list_item":
		placeholder = "{list_id}"
	case "cloudflare_zero_trust_dlp_predefined_profile":
		placeholder = "{profile_id}"
	case "cloudflare_web_analytics_rule":
		placeholder = "{ruleset_id}"
	case "cloudflare_waiting_room_rules":
		placeholder = "{waiting_room_id}"
	case "cloudflare_zero_trust_tunnel_cloudflared_config":
		placeholder = "{tunnel_id}"
	case "cloudflare_workers_script_subdomain", "cloudflare_workers_deployment", "cloudflare_workers_cron_trigger":
		placeholder = "{script_name}"
	case "cloudflare_authenticated_origin_pulls":
		placeholder = "{hostname}"
	case "cloudflare_queue_consumer":
		placeholder = "{queue_id}"
	case "cloudflare_api_shield_operation_schema_validation_settings":
		placeholder = "{operation_id}"
	case "cloudflare_observatory_scheduled_test":
		for _, id := range params {
			endpoints = append(endpoints, strings.Clone(strings.NewReplacer("{url}", url.QueryEscape(id)).Replace(endpoint)))
		}
		return endpoints
	case "cloudflare_zero_trust_dlp_custom_profile":
		placeholder = "{profile_id}"
	default:
		return endpoints
	}
	for _, id := range params {
		endpoints = append(endpoints, strings.Clone(strings.NewReplacer(placeholder, id).Replace(endpoint)))
	}
	return endpoints
}

func addAttributeKeyValue(response *[]interface{}, resourceCount int, key string, value string) {
	for i := 0; i < resourceCount; i++ {
		(*response)[i].(map[string]interface{})[key] = value
	}
}

func remapProperty(response *[]interface{}, resourceCount int, responseProperty string, remappedProperty string) {
	for i := 0; i < resourceCount; i++ {
		prop, ok := (*response)[i].(map[string]interface{})[responseProperty]
		if !ok {
			continue
		}
		(*response)[i].(map[string]interface{})[remappedProperty] = prop
	}
}

func denestResponses(response *[]interface{}, resourceCount int, nestedAttributeName string) {
	finalResponse := make([]interface{}, 0)
	r := *response
	for i := 0; i < resourceCount; i++ {
		nestedObjects := r[i].(map[string]interface{})[nestedAttributeName]
		objects := make([]interface{}, len(nestedObjects.([]interface{})))
		for j := range nestedObjects.([]interface{}) {
			o := nestedObjects.([]interface{})[j]
			objects[j] = o
		}
		finalResponse = append(finalResponse, objects...)
	}
	*response = make([]interface{}, len(finalResponse))
	for i := range finalResponse {
		(*response)[i] = finalResponse[i]
	}
}
