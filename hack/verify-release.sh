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
# It asks every VERIFY_INTERVAL seconds (30), VERIFY_ATTEMPTS times (100), which
# is a wait of up to 50 minutes for the version. Once the registry lists it and
# offers its package, an `init` that fails is tried again, the same interval
# apart and VERIFY_INSTALL_ATTEMPTS times in all (10), which is up to 5 minutes
# more. Both registries answer through a cache, and for a while the CLI can be
# told that there is no such version although this script was just shown it.
# What the CLI said is not looked at: a registry answers a version that is on
# its way in more than one way. What is found after an `init` that worked is
# looked at once, because no minute changes it.
#
# A list that has the version with another protocol or with other platforms
# than those of the tree is waited for like a list without the version: the
# script cannot tell a registry that is still reading a release from one that
# is done with it.
#
# The arithmetic: release.yml gives each of the two jobs that run this script
# 60 minutes. The script sleeps 99 times 30 seconds between its questions and
# 9 times 30 seconds between its tries, which is 54 minutes. Of the 6 that are
# left, a run uses seconds: the set-up of such a job took 4, an answer of a
# registry a tenth of one, and an `init` that installs 3 at most. The rest is
# to spare for a registry that is slow to answer. Nothing bounds the answers
# themselves but the 20 seconds that curl gives each: a registry that is slow
# with every one of them uses the rest up, and the timeout then ends the job
# without the last answer and without the way on. A test holds the three
# defaults to the timeout of the jobs.
#
# TERRAFORM_REGISTRY and TOFU_REGISTRY are the addresses that are asked for the
# list of versions.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

INTERVAL="${VERIFY_INTERVAL:-30}"
ATTEMPTS="${VERIFY_ATTEMPTS:-100}"
INSTALL_ATTEMPTS="${VERIFY_INSTALL_ATTEMPTS:-10}"

# The exit status of hack/check-install.sh for an `init` that did not install
# the version.
NOT_INSTALLED=3

# The heading of RELEASING.md that the way on names for a version that the
# registry lists and the CLI never installed.
UNINSTALLED="A registry lists a version and the CLI does not install it"

die() {
  echo "verify: $*" >&2
  exit 1
}

# whole <variable> <value>: a count that is no number would take the bound off
# a loop, because the comparison with it fails, which reads as "go on".
whole() {
  [[ "$2" =~ ^[1-9][0-9]*$ ]] || die "$1 is a whole number above zero, got '$2'"
}
whole VERIFY_INTERVAL "${INTERVAL}"
whole VERIFY_ATTEMPTS "${ATTEMPTS}"
whole VERIFY_INSTALL_ATTEMPTS "${INSTALL_ATTEMPTS}"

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

# What both CLIs send with a question, and what makes curl read the answer to
# it. The Terraform Registry keeps one copy of an answer for a request that
# takes gzip and another for one that does not, and renews each on its own:
# asked without it, the script was shown a version that the CLI was told
# nothing of.
as_the_cli=(--compressed --header 'Accept-Encoding: gzip')

# listed <address>: true when the registry lists the version as it was
# published, and offers a package of it. Otherwise `seen` says what it
# answered: "unknown" when it does not know the provider, "missing" when it
# knows other versions of it, and anything else in words.
listed() {
  local status
  status="$(curl --silent --show-error --location --max-time 20 "${as_the_cli[@]}" --output "${work}/versions" \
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
    status="$(curl --silent --show-error --location --max-time 20 "${as_the_cli[@]}" --output /dev/null \
      --write-out '%{http_code}' "${1%/versions}/${version}/download/linux/amd64" 2> "${work}/error")" || {
      seen="no answer: $(cat "${work}/error")"
      return 1
    }
    if [ "${status}" = 200 ]; then return 0; fi
    seen="the version in its list, and no package of it yet (HTTP ${status})"
  fi
  return 1
}

# way_on <cli> <what was seen>: what to do when the registry does not have the
# version, as far as its last answer tells, and when it has the version and
# the CLI was "not installed" with it.
way_on() {
  case "$1:$2" in
    tofu:*"no package of it yet"*)
      cat << EOF
The OpenTofu registry lists ${source} ${version} and does not offer its
packages yet. It publishes the two one after the other, and answers through a
cache that keeps an answer for 20 minutes, also the one that there is no
package. Start this check again.
EOF
      ;;
    *"no package of it yet"*)
      cat << EOF
The registry lists ${source} ${version} and does not offer its packages yet.
It publishes the two one after the other. Start this check again.
EOF
      ;;
    *"the version with "*)
      cat << EOF
The registry lists ${source} ${version}, and not as this tree builds it: the
last answer has what the registry says first, and what the tree says after it.
The script waited for the rest as for a version that is missing. Look at
${repository}/releases/tag/${tag}:
where the release has every archive and the manifest, and this is a checkout
of the tag, the registry has not read all of the release. Start this check
again. Where the release lacks one of them, it stays as it is: release the
next version, and say in its notes what was wrong with this one.
EOF
      ;;
    terraform:"not installed")
      cat << EOF
The Terraform Registry answers through a cache, which for half an hour may give
out the answer from before while it fetches the new one. This script asks as
the CLI does, for the copy that the CLI is given. An init that fails after it
was answered otherwise all the same, or could not fetch the files of the
release from GitHub.
Start this check again. Where the init then fails as it did now, RELEASING.md
has what is left to do, under
"${UNINSTALLED}".
EOF
      ;;
    tofu:"not installed")
      cat << EOF
The OpenTofu registry answers through a cache that keeps every answer for 20
minutes, and what the registry wrote a moment ago can be missing there for as
long.
Start this check again. Where the init then fails as it did now, RELEASING.md
has what is left to do, under
"${UNINSTALLED}".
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

# install <cli> <name of the registry>: installs the version with the CLI and
# starts it. An `init` that failed is tried again, whatever the CLI said: the
# registry was just asked and has the version, so the CLI was answered from an
# older copy, and its words depend on which of its questions got that copy.
# Everything else that hack/check-install.sh finds is final.
install() {
  local cli="$1" name="$2" try status
  for ((try = 1; ; try++)); do
    status=0
    hack/check-install.sh "${cli}" "${version}" 2> "${work}/install" || status=$?
    if [ "${status}" -ne "${NOT_INSTALLED}" ] || [ "${try}" -ge "${INSTALL_ATTEMPTS}" ]; then
      break
    fi
    echo "verify: ${cli} init did not install ${source} ${version}, try ${try} of ${INSTALL_ATTEMPTS}. The next one is in ${INTERVAL} seconds."
    sleep "${INTERVAL}"
  done
  # What the last run of the check said, and nothing of the runs before it: an
  # `init` that fails prints a screen, and the same one every time.
  cat "${work}/install" >&2
  if [ "${status}" -ne "${NOT_INSTALLED}" ]; then
    return "${status}"
  fi
  {
    echo "verify: ${cli} init did not install ${source} ${version} in ${try} tries, ${INTERVAL} seconds apart, although the ${name} lists the version and offers its package. What the last init said is above."
    way_on "${cli}" "not installed"
    echo "Never move or reuse the tag ${tag}: where a registry has read it, the old checksums stay."
  } >&2
  return 1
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
      install "${cli}" "${name}"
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
    way_on "${cli}" "${seen}"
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
