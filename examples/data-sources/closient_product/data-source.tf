data "closient_product" "organic_oats" {
  gtin = "09520000123451"
}

# The catalog is shared, so a GTIN can resolve without belonging to you.
output "owned_by_us" {
  value = data.closient_product.organic_oats.owner_id == data.closient_organization.by_name.id
}
