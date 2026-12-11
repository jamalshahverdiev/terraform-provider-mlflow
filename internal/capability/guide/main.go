// Command guide writes the compatibility guide rendered from the capability
// table to the file named as its only argument. `make docs` runs it before
// the documentation generator, which copies the guide into docs/.
package main

import (
	"fmt"
	"os"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: guide <output file>")
		os.Exit(2)
	}
	if err := os.WriteFile(os.Args[1], []byte(capability.Guide()), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
