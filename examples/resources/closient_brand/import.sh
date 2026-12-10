# Brands need a composite `<organization_id>/<brand_id>` import ID.
#
# The brand read endpoint does not return the owning organization, so it has to
# be supplied here. Importing a bare brand ID is rejected: it would leave
# `organization_id` null, and because that attribute forces replacement, the
# next plan would propose destroying the brand you just imported.
terraform import closient_brand.acme_organics aBcDeFgHiJkLmNoPqRsTuV/wXyZ0123456789AbCdEfGh
