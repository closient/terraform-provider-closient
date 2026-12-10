data "closient_brand" "by_name" {
  name = "Fernhollow Organics (Demo)"

  # Brand names are not globally unique, so scope the lookup to an organization.
  organization_id = data.closient_organization.by_name.id
}
