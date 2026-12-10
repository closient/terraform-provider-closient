terraform {
  required_providers {
    closient = {
      source  = "closient/closient"
      version = "~> 0.1"
    }
  }
}

# The API key is read from CLOSIENT_API_KEY when the argument is omitted, which
# is the recommended way to keep it out of version control.
provider "closient" {
  # api_key  = var.closient_api_key
  # base_url = "https://www.closient.com"  # the default
}
