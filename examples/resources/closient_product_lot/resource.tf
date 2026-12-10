# Destroying this resource ARCHIVES the template; it is never deleted.
resource "closient_product_lot" "standard" {
  name          = "Standard lot"
  format_string = "{YY}{####}"
}
