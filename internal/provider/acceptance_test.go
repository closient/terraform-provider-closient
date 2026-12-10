package provider

import (
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// regexpMissingAPIKey matches the diagnostic the provider emits when no
// credential is configured.
var regexpMissingAPIKey = regexp.MustCompile(`Missing Closient API key`)

// compositeBrandImportID builds the `<organization_id>/<brand_id>` import ID
// the brand resource requires, reading the brand ID out of the test state.
func compositeBrandImportID(state *terraform.State, organizationID string) (string, error) {
	instance, ok := state.RootModule().Resources["closient_brand.test"]
	if !ok {
		return "", fmt.Errorf("closient_brand.test is not in state")
	}
	return organizationID + "/" + instance.Primary.Attributes["id"], nil
}

// Acceptance tests drive a real `terraform` binary against a real Closient
// deployment. They create and destroy live records, so they are gated three
// ways and every gate must be satisfied:
//
//  1. `TF_ACC=1`  — the standard Terraform opt-in for tests that cost money or
//     mutate real state.
//  2. `CLOSIENT_API_KEY` — the credential.
//  3. `CLOSIENT_TEST_ORGANIZATION_ID` — a *disposable* organization to create
//     brands and product claims under.
//
// Point `CLOSIENT_BASE_URL` at a non-production deployment. Running these against
// production would create real brands and claim real GTINs in the shared
// catalog.
//
// Closient runs them against its testing deployment on every change, with a
// throwaway organization and a manager key minted for the run, and fails the
// run when any of them skips. `make test` without TF_ACC skips them all.

const (
	testOrganizationEnvVar = "CLOSIENT_TEST_ORGANIZATION_ID"
	testGTINEnvVar         = "CLOSIENT_TEST_GTIN"
)

// protoV6ProviderFactories wires the in-process provider into the test
// harness, so no compiled binary or plugin cache is involved.
var protoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"closient": providerserver.NewProtocol6WithError(New("acctest")()),
}

// testAccPreCheck fails the test — rather than skipping it — when TF_ACC is set
// but the supporting configuration is missing. A silent skip in that situation
// is how an acceptance suite ends up permanently green without ever running.
func testAccPreCheck(t *testing.T) {
	t.Helper()

	for _, name := range []string{apiKeyEnvVar, testOrganizationEnvVar} {
		if os.Getenv(name) == "" {
			t.Fatalf("%s must be set for acceptance tests", name)
		}
	}
	if os.Getenv(baseURLEnvVar) == "" {
		t.Logf("%s is unset — acceptance tests will run against %s. Set it to a non-production "+
			"deployment unless you intend to mutate production data.", baseURLEnvVar, "production")
	}
}

// testAccOrganizationID skips without TF_ACC, as resource.Test would, then
// checks the environment and returns the disposable organization. It runs
// before the TestCase is built: a Config string is rendered when the TestCase
// literal is evaluated, before any PreCheck runs, so a value a PreCheck
// assigned would reach the configuration empty.
func testAccOrganizationID(t *testing.T) string {
	t.Helper()

	if os.Getenv(resource.EnvTfAcc) == "" {
		t.Skipf("acceptance tests skipped unless env %q is set", resource.EnvTfAcc)
	}
	testAccPreCheck(t)
	return os.Getenv(testOrganizationEnvVar)
}

// testAccName returns a name unique to this run. Organization names are unique
// on the live site, so a fixed name collides with any record an interrupted
// run left behind.
func testAccName(prefix string) string {
	return acctest.RandomWithPrefix(prefix)
}

// testGTIN returns a GTIN safe to claim and unclaim. It has no default,
// because claiming an arbitrary GTIN in the shared catalog affects whoever
// really owns it.
func testGTIN(t *testing.T) string {
	t.Helper()

	gtin := os.Getenv(testGTINEnvVar)
	if gtin == "" {
		t.Skipf("%s is unset; skipping the product lifecycle test rather than claiming an arbitrary GTIN",
			testGTINEnvVar)
	}
	return gtin
}

// TestAccOrganizationResource has no import step: an organization this
// resource creates answers only to its founding key, which an import cannot
// recover, so the provider's own key gets 404 for it by design.
func TestAccOrganizationResource(t *testing.T) {
	testAccOrganizationID(t)
	name := testAccName("tf-acc-organization")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "closient_organization" "test" {
  name     = %q
  country  = "US"
  is_brand = true

  metadata = {
    managed_by = "terraform-acceptance-test"
  }
}
`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("closient_organization.test", "name", name),
					resource.TestCheckResourceAttr("closient_organization.test", "country", "US"),
					resource.TestCheckResourceAttr("closient_organization.test", "is_brand", "true"),
					resource.TestCheckResourceAttr("closient_organization.test", "metadata.managed_by",
						"terraform-acceptance-test"),
					resource.TestCheckResourceAttrSet("closient_organization.test", "id"),
					resource.TestCheckResourceAttrSet("closient_organization.test", "api_key"),
				),
			},
			{
				Config: fmt.Sprintf(`
resource "closient_organization" "test" {
  name     = "%s-renamed"
  country  = "CA"
  is_brand = false
}
`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("closient_organization.test", "name", name+"-renamed"),
					resource.TestCheckResourceAttr("closient_organization.test", "country", "CA"),
					resource.TestCheckResourceAttr("closient_organization.test", "is_brand", "false"),
					// Metadata removed from config must be cleared server-side,
					// not merely omitted from the request.
					resource.TestCheckNoResourceAttr("closient_organization.test", "metadata.managed_by"),
				),
			},
		},
	})
}

func TestAccBrandResource(t *testing.T) {
	organizationID := testAccOrganizationID(t)
	name := testAccName("tf-acc-brand")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "closient_brand" "test" {
  organization_id = %q
  name            = %q
  website         = "https://example.com"
  description     = "Created by the Closient provider acceptance suite."
  instagram       = "https://instagram.com/example"
}
`, organizationID, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("closient_brand.test", "name", name),
					resource.TestCheckResourceAttr("closient_brand.test", "website", "https://example.com"),
					// Social handles are update-only on the API; this asserts
					// the resource's post-create PATCH actually ran.
					resource.TestCheckResourceAttr("closient_brand.test", "instagram",
						"https://instagram.com/example"),
					resource.TestCheckResourceAttr("closient_brand.test", "has_social_links", "true"),
					resource.TestCheckResourceAttrSet("closient_brand.test", "created"),
				),
			},
			{
				ResourceName: "closient_brand.test",
				ImportState:  true,
				// The composite form is required: the brand read endpoint does
				// not return the owning organization.
				ImportStateIdFunc: func(state *terraform.State) (string, error) {
					return compositeBrandImportID(state, organizationID)
				},
				ImportStateVerify: true,
			},
			{
				Config: fmt.Sprintf(`
resource "closient_brand" "test" {
  organization_id = %q
  name            = "%s-renamed"
}
`, organizationID, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("closient_brand.test", "name", name+"-renamed"),
					// website/instagram dropped from config must be cleared,
					// which is what clearableString exists to guarantee.
					resource.TestCheckNoResourceAttr("closient_brand.test", "website"),
					resource.TestCheckNoResourceAttr("closient_brand.test", "instagram"),
				),
			},
		},
	})
}

func TestAccProductResource(t *testing.T) {
	organizationID := testAccOrganizationID(t)
	gtin := testGTIN(t)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "closient_product" "test" {
  gtin              = %q
  organization_id   = %q
  product_name      = "TF Acceptance Oats"
  description       = "Created by the Closient provider acceptance suite."
  country_of_origin = "US"
  net_content       = "340g"
}
`, gtin, organizationID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("closient_product.test", "product_name", "TF Acceptance Oats"),
					resource.TestCheckResourceAttr("closient_product.test", "is_claimed", "true"),
					resource.TestCheckResourceAttr("closient_product.test", "owner_id", organizationID),
					resource.TestCheckResourceAttrSet("closient_product.test", "normalized_gtin"),
				),
			},
			{
				ResourceName: "closient_product.test",
				ImportState:  true,
				// A bare GTIN suffices here — unlike brands, ProductOut carries
				// owner_id, so organization_id is recovered on refresh.
				ImportStateId:     gtin,
				ImportStateVerify: true,
				// `ingredients` is write-only (the API never echoes it back),
				// so it cannot survive an import round trip.
				ImportStateVerifyIgnore: []string{"ingredients"},
			},
			{
				Config: fmt.Sprintf(`
resource "closient_product" "test" {
  gtin            = %q
  organization_id = %q
  product_name    = "TF Acceptance Oats (updated)"
  net_content     = "500g"
}
`, gtin, organizationID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("closient_product.test", "product_name",
						"TF Acceptance Oats (updated)"),
					resource.TestCheckResourceAttr("closient_product.test", "net_content", "500g"),
				),
			},
		},
	})
}

func TestAccOrganizationDataSource(t *testing.T) {
	organizationID := testAccOrganizationID(t)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
data "closient_organization" "by_id" {
  id = %q
}
`, organizationID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("data.closient_organization.by_id", "name"),
					resource.TestCheckResourceAttrSet("data.closient_organization.by_id", "country"),
				),
			},
		},
	})
}

// TestAccProviderRejectsAMissingAPIKey does not need credentials: it asserts
// the provider fails with a useful message rather than a bare 401 when no key
// is configured at all.
func TestAccProviderRejectsAMissingAPIKey(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is unset")
	}
	t.Setenv(apiKeyEnvVar, "")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
provider "closient" {}

data "closient_organization" "test" {
  id = "does-not-matter"
}
`,
				ExpectError: regexpMissingAPIKey,
			},
		},
	})
}

func TestAccProductLotResource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "closient_product_lot" "test" {
  name          = "tf-acc-lot"
  format_string = "{YY}{####}"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("closient_product_lot.test", "name", "tf-acc-lot"),
					resource.TestCheckResourceAttr("closient_product_lot.test", "target_field", "lot"),
					resource.TestCheckResourceAttr("closient_product_lot.test", "is_archived", "false"),
					resource.TestCheckResourceAttrSet("closient_product_lot.test", "id"),
				),
			},
			{
				ResourceName:      "closient_product_lot.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: `
resource "closient_product_lot" "test" {
  name          = "tf-acc-lot-renamed"
  format_string = "{YY}{####}"
  description   = "Updated by the acceptance suite."
}
`,
				Check: resource.TestCheckResourceAttr("closient_product_lot.test", "name", "tf-acc-lot-renamed"),
			},
		},
	})
}

func TestAccProductLinkResource(t *testing.T) {
	organizationID := testAccOrganizationID(t)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "closient_product_link" "test" {
  organization_id  = %q
  scope_type       = "ORGANIZATION"
  order_index      = 900
  destination_type = "CUSTOM_URL"
  custom_url       = "https://example.com/tf-acc"
  days_of_week     = [0, 1]
}
`, organizationID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("closient_product_link.test", "order_index", "900"),
					resource.TestCheckResourceAttr("closient_product_link.test", "on_custom_url_dead", "SKIP_RULE"),
					resource.TestCheckResourceAttr("closient_product_link.test", "days_of_week.#", "2"),
				),
			},
			{
				ResourceName:      "closient_product_link.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// days_of_week removed from configuration must clear server-side.
				Config: fmt.Sprintf(`
resource "closient_product_link" "test" {
  organization_id  = %q
  scope_type       = "ORGANIZATION"
  order_index      = 901
  destination_type = "CUSTOM_URL"
  custom_url       = "https://example.com/tf-acc"
}
`, organizationID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("closient_product_link.test", "order_index", "901"),
					resource.TestCheckNoResourceAttr("closient_product_link.test", "days_of_week"),
				),
			},
		},
	})
}
