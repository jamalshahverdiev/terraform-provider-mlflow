// Command terraform-provider-mlflow is a Terraform and OpenTofu provider for
// a self-hosted MLflow server.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/provider"
)

// version is set by the release build. A build from a working tree says
// "dev", which also ends up in the User-Agent the server sees. The flag
// -version prints it, so that the build of a release can be asked what it
// calls itself before it is published.
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run the provider with support for debuggers such as delve")
	show := flag.Bool("version", false, "print the version of the provider and exit")
	flag.Parse()
	if *show {
		fmt.Println(version)
		return
	}

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: provider.Address,
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
