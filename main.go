// terraform-provider-closient is the Terraform plugin binary for the
// `closient` provider.
//
// Build and install it into the local plugin cache with `make install`, or run
// it against a live Terraform with `TF_REATTACH_PROVIDERS` after starting it
// with `-debug`.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/closient/terraform-provider-closient/internal/provider"
)

// version is overridden at release time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run the provider with support for debuggers like delve")
	flag.Parse()

	options := providerserver.ServeOpts{
		// The address must match the Terraform Registry namespace and provider
		// name exactly, or `terraform init` cannot resolve the plugin.
		Address: "registry.terraform.io/closient/closient",
		Debug:   debug,
	}

	if err := providerserver.Serve(context.Background(), provider.New(version), options); err != nil {
		log.Fatal(err.Error())
	}
}
