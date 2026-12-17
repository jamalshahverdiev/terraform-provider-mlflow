#!/usr/bin/env bash
# Looks at the archives goreleaser left in dist/, before anybody else gets
# them. A file with another name is one the registries do not find, and a
# version that was published with it cannot be repaired.
#
#   hack/archives.sh check <version>
#       Fail unless dist/ has the archive of every platform and no other, each
#       with the binary of that version and the licence, and checksums that
#       cover the archives and the registry manifest. The binary for this
#       machine is started and asked for its version.
#
#   hack/archives.sh try <terraform|tofu>
#       Check dist/, then install the provider from it: the archives become a
#       filesystem mirror, and the CLI installs from that mirror alone.
#
#   hack/archives.sh platforms
#       Print the platforms a release is built for, one on a line.
#
# The version is written without the v of its tag. Needs jq and unzip.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

NAME=terraform-provider-mlflow
MANIFEST=terraform-registry-manifest.json

# The targets of .goreleaser.yml. A test holds the two lists to each other.
PLATFORMS=(linux_amd64 linux_arm64 linux_arm darwin_amd64 darwin_arm64 windows_amd64 freebsd_amd64)

work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

die() {
  echo "archives: $*" >&2
  exit 1
}

# same <what> <expected lines> <actual lines>: fail with both when they are
# not the same set.
same() {
  local expected actual
  expected="$(sort <<< "$2")"
  actual="$(sort <<< "$3")"
  [ "${expected}" = "${actual}" ] || die "$1: expected
${expected}
and found
${actual}"
}

check() {
  local version="$1" platform binary zips=()
  for platform in "${PLATFORMS[@]}"; do
    zips+=("${NAME}_${version}_${platform}.zip")
  done
  same "the archives in dist/" "$(printf '%s\n' "${zips[@]}")" \
    "$(find dist -maxdepth 1 -name '*.zip' -printf '%f\n')"

  # The release page gives the manifest the name it has in the checksums, so
  # they are checked in a directory where it has that name.
  local sums="${NAME}_${version}_SHA256SUMS" manifest="${NAME}_${version}_manifest.json"
  [ -f "dist/${sums}" ] || die "dist/ has no ${sums}"
  same "the files that dist/${sums} covers" "$(printf '%s\n' "${zips[@]}" "${manifest}")" \
    "$(awk '{ print $2 }' "dist/${sums}")"
  rm -rf "${work}/release"
  mkdir "${work}/release"
  ln -s "${PWD}/dist/"*.zip "${work}/release/"
  ln -s "${PWD}/${MANIFEST}" "${work}/release/${manifest}"
  (cd "${work}/release" && sha256sum --check --strict --quiet) < "dist/${sums}" ||
    die "the files are not those dist/${sums} was written for"

  for platform in "${PLATFORMS[@]}"; do
    binary="${NAME}_v${version}"
    if [[ "${platform}" == windows_* ]]; then binary+=.exe; fi
    same "the files in the archive for ${platform}" "$(printf '%s\n' LICENSE "${binary}")" \
      "$(unzip -Z1 "dist/${NAME}_${version}_${platform}.zip")"
  done

  # The linker does not complain when the variable it is told to set does not
  # exist; the provider would go on calling itself "dev". A search for the
  # version in the file does not find that: Go writes the versions of the
  # dependencies into it, and one of them may contain this one. Every platform
  # is linked with the same flags, so one binary speaks for all.
  local own called
  case "$(uname -sm)" in
    "Linux x86_64") own=linux_amd64 ;;
    "Linux aarch64") own=linux_arm64 ;;
    *) die "no archive has a binary this script can start on $(uname -sm): it needs Linux on amd64 or arm64" ;;
  esac
  unzip -p "dist/${NAME}_${version}_${own}.zip" "${NAME}_v${version}" > "${work}/binary"
  chmod +x "${work}/binary"
  # Without the environment, which in the job that publishes has a token.
  called="$(env -i "${work}/binary" -version)" || die "the binary for ${own} does not start"
  [ "${called}" = "${version}" ] || die "the provider calls itself '${called}', not ${version}"
  echo "archives: dist/ has the ${#PLATFORMS[@]} archives of ${version}, and checksums that fit."
}

try() {
  local cli="$1" version host source mirror
  case "${cli}" in
    terraform) host=registry.terraform.io ;;
    tofu) host=registry.opentofu.org ;;
    *) die "the CLI is terraform or tofu, not '${cli}'" ;;
  esac
  [ -f dist/metadata.json ] || die "dist/ holds no build: run make release-snapshot"
  version="$(jq --raw-output .version dist/metadata.json)"
  check "${version}"
  # The registries find a provider by the name of its repository.
  source="$(sed -nE 's#^module github\.com/([^/]+)/terraform-provider-([^/]+)$#\1/\2#p' go.mod)"
  mirror="${work}/mirror"
  mkdir -p "${mirror}/${host}/${source}"
  cp "dist/${NAME}_${version}_"*.zip "${mirror}/${host}/${source}/"
  hack/check-install.sh "${cli}" "${version}" "${mirror}"
}

case "$#:${1:-}" in
  2:check | 2:try) "$1" "$2" ;;
  1:platforms) printf '%s\n' "${PLATFORMS[@]}" ;;
  *) die "usage: hack/archives.sh check <version> | try <terraform|tofu> | platforms" ;;
esac
