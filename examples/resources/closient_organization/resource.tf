resource "closient_organization" "acme" {
  name     = "Fernhollow Pantry (Demo)"
  country  = "US"
  is_brand = true

  metadata = {
    cost_center = "catalog"
    managed_by  = "terraform"
  }
}

# The provider's own key cannot act inside the new organization; its founding
# key can. Hand it to the configuration that manages the organization's brands
# and products, for example through your secret store.
output "acme_api_key" {
  value     = closient_organization.acme.api_key
  sensitive = true
}
