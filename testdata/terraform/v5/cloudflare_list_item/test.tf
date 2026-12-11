resource "cloudflare_list_item" "terraform_managed_resource_0" {
  account_id = "f037e56e89293a057740de681ac9abbe"
  comment    = "okhejrsmza"
  list_id    = "2a4b8b2017aa4b3cb9e1151b52c81d22"
  redirect = {
    include_subdomains    = false
    preserve_path_suffix  = false
    preserve_query_string = false
    source_url            = "example.com/"
    status_code           = 301
    subpath_matching      = false
    target_url            = "https://example1.com"
  }
}

resource "cloudflare_list_item" "terraform_managed_resource_1" {
  account_id = "f037e56e89293a057740de681ac9abbe"
  comment    = "second page item"
  list_id    = "2a4b8b2017aa4b3cb9e1151b52c81d22"
  redirect = {
    include_subdomains    = false
    preserve_path_suffix  = false
    preserve_query_string = false
    source_url            = "example.com/second"
    status_code           = 301
    subpath_matching      = false
    target_url            = "https://example1.com"
  }
}

