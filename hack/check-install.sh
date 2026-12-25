#!/usr/bin/env bash
# Installs one version of the provider as a user does, with `init` in an
# empty directory, and starts it: `providers schema` asks the running provider
# what it has, and the answer has to be every data source and resource of this
# tree.
#
#   hack/check-install.sh <terraform|tofu> <version> [<filesystem mirror>]
#
# Without a mirror the provider comes from the registry of the CLI, and its
# signature has to be one the CLI could check. Nothing of the machine's own
# configuration of the CLI is used. Needs jq.
#
# The exit status is for a caller that waits for a registry. It is 3 when
# `init` did not install the version, and for nothing else: that is what a
# registry answers for a while with a version that is on its way. It is 2 for
# a wrong usage, and any other status but 0 for what no wait changes: whatever
# is wrong before the `init`, or after one that worked.
set -euo pipefail

if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
  echo "usage: hack/check-install.sh <terraform|tofu> <version> [<filesystem mirror>]" >&2
  exit 2
fi
cli="$1"
version="$2"
mirror="${3:-}"

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# The registries find a provider by the name of its repository.
source="$(sed -nE 's#^module github\.com/([^/]+)/terraform-provider-([^/]+)$#\1/\2#p' "${root}/go.mod")"

work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
mkdir "${work}/home" "${work}/configuration"

die() {
  echo "install: $*" >&2
  exit 1
}

if [ -n "${mirror}" ]; then
  # No `direct` block: what the mirror does not have is not looked for
  # anywhere else.
  printf 'provider_installation {\n  filesystem_mirror {\n    path = "%s"\n  }\n}\n' "${mirror}" > "${work}/cli.tfrc"
else
  printf 'provider_installation {\n  direct {}\n}\n' > "${work}/cli.tfrc"
fi
cat > "${work}/configuration/main.tf" << EOF
terraform {
  required_providers {
    mlflow = {
      source  = "${source}"
      version = "${version}"
    }
  }
}
EOF

# A plugin cache, a mirror or a development override of this machine would
# answer for the registry.
run() {
  (cd "${work}/configuration" &&
    env -i PATH="${PATH}" HOME="${work}/home" TF_CLI_CONFIG_FILE="${work}/cli.tfrc" CHECKPOINT_DISABLE=1 "${cli}" "$@")
}

# Before the `init`: a CLI that is not there is no version that is on its way.
command -v "${cli}" > /dev/null || die "${cli} is not on the PATH"

run init -no-color -input=false > "${work}/init.log" 2>&1 || {
  cat "${work}/init.log" >&2
  echo "install: ${cli} init did not install ${source} ${version}" >&2
  exit 3
}
if [ -z "${mirror}" ]; then
  installed="$(grep --fixed-strings "Installed ${source} v${version}" "${work}/init.log" || true)"
  [[ "${installed}" == *"key ID"* ]] || {
    cat "${work}/init.log" >&2
    die "${cli} installed ${source} ${version} without checking a signature: the registry has no signing key for it"
  }
  echo "install: ${installed#- }"
fi

run providers schema -json > "${work}/schema.json" || die "${cli} could not start ${source} ${version}"

# same <kind> <directory of examples> <key of the schema>: every data source
# and resource has an example, under its name.
same() {
  local expected actual
  expected="$(find "${root}/examples/$2" -mindepth 1 -maxdepth 1 -type d -printf '%f\n' | sort)"
  actual="$(jq --raw-output ".provider_schemas[] | .$3 // {} | keys[]" "${work}/schema.json" | sort)"
  [ "${expected}" = "${actual}" ] || die "${source} ${version} has the $1
${actual:-(none)}
and this tree has
${expected}"
}
same "data sources" data-sources data_source_schemas
same resources resources resource_schemas

echo "install: ${cli} installed and started ${source} ${version}, with every data source and resource of this tree."
