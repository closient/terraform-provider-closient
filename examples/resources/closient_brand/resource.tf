resource "closient_brand" "acme_organics" {
  organization_id = data.closient_organization.by_name.id
  name            = "Fernhollow Organics (Demo)"
  website         = "https://organics.fernhollow.example"
  description     = "Fernhollow's organic product line."
}
