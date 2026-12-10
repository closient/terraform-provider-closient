resource "closient_product" "organic_oats" {
  gtin            = "09520000123451"
  organization_id = data.closient_organization.by_name.id

  product_name      = "Organic Rolled Oats"
  brand             = closient_brand.acme_organics.name
  description       = "Whole grain rolled oats, 340g."
  country_of_origin = "US"
  net_content       = "340g"

  gpc_brick_code = "10000159"

  metadata = {
    sku = "ACME-OAT-340"
  }
}
