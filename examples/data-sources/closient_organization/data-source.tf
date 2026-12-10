# By identifier.
data "closient_organization" "by_id" {
  id = "aBcDeFgHiJkLmNoPqRsTuV"
}

# Or by name. An API key sees only its own organization, so this finds the
# organization the key belongs to.
data "closient_organization" "by_name" {
  name = "Fernhollow Pantry (Demo)"
}
