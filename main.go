// Command terraform-provider-mlflow is a Terraform and OpenTofu provider for
// a self-hosted MLflow server.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/provider"
)

// version is set by the release build. A build from a working tree says
// "dev", which also ends up in the User-Agent the server sees.
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run the provider with support for debuggers such as delve")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: provider.Address,
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
