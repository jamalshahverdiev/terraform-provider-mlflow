#!/usr/bin/env bash
# Proves that a published release reaches its users: waits until the registry
# lists the version, installs it with `init` in an empty directory and starts
# it. A release on GitHub that no registry lists is one nobody can install.
#
#   hack/verify-release.sh <tag> [terraform|tofu]
#
# With terraform it looks at the Terraform Registry, with tofu at the OpenTofu
# registry, and without either at both, one after the other. It only reads.
# What the release has to contain is read from the tree, so run it in a
# checkout of the tag. Needs curl and jq.
#
# It asks every VERIFY_INTERVAL seconds (30), VERIFY_ATTEMPTS times (60), which
# is half an hour. TERRAFORM_REGISTRY and TOFU_REGISTRY are the addresses that
# are asked for the list of versions.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

INTERVAL="${VERIFY_INTERVAL:-30}"
ATTEMPTS="${VERIFY_ATTEMPTS:-60}"

die() {
  echo "verify: $*" >&2
  exit 1
}

[ "$#" -ge 1 ] && [ "$#" -le 2 ] || die "usage: hack/verify-release.sh <tag> [terraform|tofu]"
tag="$1"
[[ "${tag}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[a-z0-9.]+)?$ ]] ||
  die "the version has to be a tag such as v1.2.3 or v1.2.3-rc.1, got '${tag}'"
version="${tag#v}"
case "${2:-both}" in
  terraform | tofu) clis=("$2") ;;
  both) clis=(terraform tofu) ;;
  *) die "the CLI is terraform or tofu, not '$2'" ;;
esac

repository="$(sed -nE 's#^module (github\.com/.+)$#https://\1#p' go.mod)"
# The registries find a provider by the name of its repository.
source="$(sed -nE 's#^module github\.com/([^/]+)/terraform-provider-([^/]+)$#\1/\2#p' go.mod)"

work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

# What the registry has to say about the version: the protocol of the
# manifest, and every platform.
jq --null-input --compact-output --sort-keys \
  --argjson protocols "$(jq .metadata.protocol_versions terraform-registry-manifest.json)" \
  --arg platforms "$(hack/archives.sh platforms)" \
  '{protocols: $protocols, platforms: ($platforms | split("\n") | sort)}' > "${work}/expected"

# listed <address>: true when the registry lists the version as it was
# published, and offers a package of it. Otherwise `seen` says what it
# answered: "unknown" when it does not know the provider, "missing" when it
# knows other versions of it, and anything else in words.
listed() {
  local status
  status="$(curl --silent --show-error --location --max-time 20 --output "${work}/versions" \
    --write-out '%{http_code}' "$1" 2> "${work}/error")" || {
    seen="no answer: $(cat "${work}/error")"
    return 1
  }
  case "${status}" in
    200) ;;
    404)
      seen=unknown
      return 1
      ;;
    *)
      seen="HTTP ${status}"
      return 1
      ;;
  esac
  jq --compact-output --sort-keys --arg version "${version}" \
    '.versions[] | select(.version == $version)
      | {protocols, platforms: (.platforms | map("\(.os)_\(.arch)") | sort)}' \
    "${work}/versions" > "${work}/found" 2> "${work}/error" || {
    seen="an answer that is no list of versions: $(head --lines=1 "${work}/error")"
    return 1
  }
  if [ ! -s "${work}/found" ]; then
    seen=missing
  elif ! cmp --silent "${work}/found" "${work}/expected"; then
    seen="the version with $(cat "${work}/found"), and not with $(cat "${work}/expected")"
  else
    # A registry can list a version before it offers its packages: the
    # OpenTofu registry did so for five minutes, in which the CLI was told
    # that the version has no package for the platform.
    status="$(curl --silent --show-error --location --max-time 20 --output /dev/null \
      --write-out '%{http_code}' "${1%/versions}/${version}/download/linux/amd64" 2> "${work}/error")" || {
      seen="no answer: $(cat "${work}/error")"
      return 1
    }
    if [ "${status}" = 200 ]; then return 0; fi
    seen="the version in its list, and no package of it yet (HTTP ${status})"
  fi
  return 1
}

# way_on <cli>: what to do when the registry does not have the version, as far
# as its last answer tells.
way_on() {
  case "$1:${seen}" in
    *"no package of it yet"*)
      cat << EOF
The registry lists ${source} ${version} and does not offer its packages yet.
It publishes the two one after the other, some minutes apart. Start this check
again.
EOF
      ;;
    terraform:unknown)
      cat << EOF
The Terraform Registry does not know ${source}. Publish it once by hand, when
its first release is public: sign in on https://registry.terraform.io with
GitHub, Publish > Provider, and choose the repository. Then start this check
again.
EOF
      ;;
    terraform:missing)
      cat << EOF
The Terraform Registry knows ${source} and not this version. It learns of a
release from a webhook of the repository:
  1. Look at ${repository}/releases/tag/${tag}: the
     release has to be public, with the archives, the manifest, the checksums
     and their signature. The signing key has to be in the registry, under
     User Settings > Signing Keys.
  2. In the settings of the repository, delete every webhook for
     registry.terraform.io. Then, in the settings of the provider in the
     registry, press Resync, which makes a new webhook. Start this check again.
  3. If the version still does not appear, write to
     terraform-registry@hashicorp.com with the name of the provider and the
     version.
EOF
      ;;
    tofu:unknown)
      cat << EOF
The OpenTofu registry does not know ${source}. A provider gets there through
the form "Submit new Provider", and its key through "Submit new Provider
Signing Key", both under https://github.com/opentofu/registry/issues/new/choose
in a browser. The maintainers look at each. Once both are merged, start this
check again.
EOF
      ;;
    tofu:missing)
      cat << EOF
The OpenTofu registry knows ${source} and not this version. It looks at the
tags of every provider four times an hour, and waits longer after each look at
a tag whose release had no files yet. So a release that was approved long after
its tag was pushed comes later. Start this check again in a few hours.
EOF
      ;;
  esac
}

verify() {
  local cli="$1" name address attempt
  case "${cli}" in
    terraform)
      name="Terraform Registry"
      address="${TERRAFORM_REGISTRY:-https://registry.terraform.io}/v1/providers/${source}/versions"
      ;;
    tofu)
      name="OpenTofu registry"
      address="${TOFU_REGISTRY:-https://registry.opentofu.org}/v1/providers/${source}/versions"
      ;;
  esac
  seen=""
  for ((attempt = 1; attempt <= ATTEMPTS; attempt++)); do
    if listed "${address}"; then
      echo "verify: the ${name} lists ${source} ${version}."
      hack/check-install.sh "${cli}" "${version}"
      return
    fi
    if [ "${attempt}" -eq 1 ]; then
      echo "verify: waiting for ${source} ${version} in the ${name} (${seen})."
    fi
    if [ "${attempt}" -lt "${ATTEMPTS}" ]; then
      sleep "${INTERVAL}"
    fi
  done
  {
    echo "verify: the ${name} does not list ${source} ${version} after ${ATTEMPTS} questions. The last answer: ${seen}."
    way_on "${cli}"
    echo "Never move or reuse the tag ${tag}: where a registry has read it, the old checksums stay."
  } >&2
  return 1
}

failed=0
for cli in "${clis[@]}"; do
  # In a process of its own, so that the other registry is looked at whatever
  # happens here.
  (verify "${cli}") || failed=1
done
exit "${failed}"
