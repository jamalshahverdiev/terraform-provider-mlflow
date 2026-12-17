package capability

import (
	"fmt"
	"strings"
)

// Guide renders the compatibility guide of the provider docs from the tables
// of this package, so the docs cannot promise what the code does not check.
func Guide() string {
	var page strings.Builder
	page.WriteString(guideHeader)
	fmt.Fprintf(&page, guideMLflow, Oldest())
	for _, version := range tested {
		fmt.Fprintf(&page, "- MLflow %s\n", version)
	}
	fmt.Fprintf(&page, guideCLI, OldestTerraform, OldestOpenTofu)
	page.WriteString(guideFeatures)
	for _, row := range table {
		fmt.Fprintf(&page, "| %s | %s | %s |\n", row.Label, sinceText(row.Since), needsText(row))
	}
	page.WriteString(guideWebhooks)
	return page.String()
}

const guideHeader = `---
page_title: "Compatibility"
subcategory: ""
description: |-
  The MLflow, Terraform and OpenTofu releases the provider supports, and what each group of objects needs.
---

# Compatibility

<!-- Generated from the table in internal/capability. Change the table and run "make docs". -->
`

const guideMLflow = `
## MLflow

The provider needs MLflow %s or newer. It asks the server for its version on
first use and refuses an older one.

Every change to the provider is tested against real servers of these releases,
with and without the basic-auth app, with workspaces, on SQLite and on
PostgreSQL:

`

const guideCLI = `
Releases in between and newer ones are expected to work. They are not tested
until this list names them.

## Terraform and OpenTofu

| CLI | Oldest supported release |
|---|---|
| Terraform | %s |
| OpenTofu | %s |

The acceptance tests run with the oldest supported and with a current release
of both.
`

const guideFeatures = `
## What each group of objects needs

A resource or data source whose requirement is not met fails with one
sentence that names the requirement and what the server reported. The
` + "`mlflow_server`" + ` data source shows what the provider found.

| Objects | In MLflow since | The server also needs |
|---|---|---|
`

const guideWebhooks = `
One row is no requirement. Where the server cannot remove the description or
the secret of a webhook, the plan replaces the ` + "`mlflow_webhook`" + ` resource
instead.
`

func sinceText(since Version) string {
	if since.IsZero() {
		return "every supported release"
	}
	return since.String()
}

func needsText(row Requirement) string {
	var needs []string
	if row.SQLStore {
		needs = append(needs, "a database as the backend store")
	}
	if row.GatewayEnabled {
		needs = append(needs, "the AI Gateway enabled")
	}
	if row.WorkspacesEnabled {
		needs = append(needs, "workspaces (`--enable-workspaces`)")
	}
	if row.AuthApp {
		needs = append(needs, "the basic-auth app")
	}
	switch {
	case row.Admin && row.AuthApp:
		needs = append(needs, "an administrator as the provider's user")
	case row.Admin:
		needs = append(needs, "an administrator as the provider's user where the basic-auth app runs")
	}
	if len(needs) == 0 {
		return "nothing more"
	}
	return strings.Join(needs, "; ")
}
