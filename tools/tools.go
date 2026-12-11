//go:build generate

// Package tools pins the documentation generator in a module of its own,
// so that its many dependencies stay out of the provider's go.mod and out
// of the binary. `make docs` runs the directives below.
package tools

import (
	// The generator is run with `go run`; the import keeps it in go.mod.
	_ "github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs"
)

// The examples are shown in the docs as they are, so they are formatted first.
//go:generate terraform fmt -recursive ../examples/

// docs/ is written from the schema of the built provider, templates/ and examples/.
//go:generate go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs generate --provider-dir .. --provider-name mlflow
