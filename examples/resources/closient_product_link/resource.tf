# Rules in one scope run in ascending order_index; the first match wins.
# Leave gaps (10, 20, 30) so a rule can be inserted without renumbering.
resource "closient_product_link" "holiday" {
  organization_id  = data.closient_organization.by_name.id
  scope_type       = "PRODUCT"
  scope_id         = closient_product.organic_oats.id
  order_index      = 10
  destination_type = "CUSTOM_URL"
  custom_url       = "https://fernhollow.example/holiday"

  annual_start_mmdd = "11-15"
  annual_end_mmdd   = "01-05"
}

resource "closient_product_link" "default" {
  organization_id  = data.closient_organization.by_name.id
  scope_type       = "PRODUCT"
  scope_id         = closient_product.organic_oats.id
  order_index      = 100
  destination_type = "HOSTED_PAGE"
}
