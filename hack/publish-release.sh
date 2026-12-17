#!/usr/bin/env bash
# Builds, signs and publishes the release of the tag that is checked out. The
# job "Publish" of .github/workflows/release.yml runs it, after the jobs that
# check the tag.
#
#   hack/publish-release.sh <tag>
#   hack/publish-release.sh --dry-run <tag>     everything up to the upload
#
# Both registries keep a version as it was first published. So everything is
# compared before the one step that cannot be taken back, which is the last:
#
#   1. Where the release is public already, nothing is built and nothing is
#      changed: the script says whether the release is complete, and ends.
#   2. The signing key is imported into a keyring of its own and tried.
#   3. goreleaser builds the archives, signs the checksums and uploads them to
#      a draft, which no registry sees. The draft of an earlier run that
#      stopped half way is replaced.
#   4. The archives, the checksums and the signature are checked, and the
#      files of the draft are compared with them.
#   5. The draft is made public, with the section of the changelog as its
#      notes.
#
# It can be started again after a failure at any point. Environment:
#
#   GPG_PRIVATE_KEY    the armored private key, RSA of at least 4096 bits
#   PASSPHRASE         its passphrase
#   GITHUB_REPOSITORY  owner/name, as GitHub Actions sets it
#   GITHUB_TOKEN       may write the contents of that repository
#   CHECKED_SUMS       the SHA-256 of the checksum file of the archives that
#                      were tried before, as `make release-build` writes it
#
# A dry run needs the first two, and compares with CHECKED_SUMS when it is set.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

NAME=terraform-provider-mlflow
MANIFEST=terraform-registry-manifest.json

die() {
  echo "publish: $*" >&2
  exit 1
}

dry_run=false
if [ "${1:-}" = "--dry-run" ]; then
  dry_run=true
  shift
fi
[ "$#" -eq 1 ] || die "usage: hack/publish-release.sh [--dry-run] <tag>"
tag="$1"
hack/release.sh check "${tag}"
hack/release.sh tagged "${tag}"
version="${tag#v}"
sums="${NAME}_${version}_SHA256SUMS"

if [ -z "${GPG_PRIVATE_KEY:-}" ] || [ -z "${PASSPHRASE:-}" ]; then
  die "GPG_PRIVATE_KEY or PASSPHRASE is empty: both are secrets of the environment \"release\" of the repository." \
    "RELEASING.md says how they are made. Nothing was built or published."
fi
if ! "${dry_run}"; then
  : "${GITHUB_REPOSITORY:?}" "${GITHUB_TOKEN:?}" "${CHECKED_SUMS:?}"
fi

# releases <draft>: the releases of the tag that are drafts, or are not, one
# JSON object on a line. The list is the one question that shows drafts too.
releases() {
  GH_TOKEN="${GITHUB_TOKEN}" gh api --paginate "repos/${GITHUB_REPOSITORY}/releases?per_page=100" \
    --jq '.[] | {id, tag_name, draft, html_url, assets: (.assets | map({id, name, digest, state}))}' |
    jq --compact-output --arg tag "${tag}" --argjson draft "$1" 'select(.tag_name == $tag and .draft == $draft)'
}

# asset_digests <release>: "<sha256>  <name>" of every file that was uploaded
# whole, as GitHub computed it, sorted.
asset_digests() {
  jq --raw-output '.assets[] | select(.state == "uploaded") | "\(.digest | sub("^sha256:"; ""))  \(.name)"' <<< "$1" |
    sort
}

# complete_release <release> <digests>: the lines asset_digests prints for the
# release when it is complete. The checksum file is the one that was checked,
# so it says what the archives and the manifest have to be. The signature is
# another one each time it is made, and counts by its name.
complete_release() {
  local id text signature
  id="$(jq --arg name "${sums}" '.assets[] | select(.name == $name) | .id' <<< "$1")"
  if [ -n "${id}" ]; then
    text="$(GH_TOKEN="${GITHUB_TOKEN}" gh api --header "Accept: application/octet-stream" \
      "repos/${GITHUB_REPOSITORY}/releases/assets/${id}")" ||
      die "GitHub did not return the checksums of ${tag}. Start the job again."
    if [ "$(sha256sum <<< "${text}")" = "${CHECKED_SUMS}  -" ]; then echo "${text}"; fi
  fi
  echo "${CHECKED_SUMS}  ${sums}"
  signature="$(awk -v name="${sums}.sig" '$2 == name' <<< "$2")"
  echo "${signature:-(any)  ${sums}.sig}"
}

# 1. What is public is never touched.
if ! "${dry_run}"; then
  public="$(releases false)"
  if [ -n "${public}" ]; then
    digests="$(asset_digests "${public}")"
    expected="$(complete_release "${public}" "${digests}" | sort)"
    [ "${digests}" = "${expected}" ] ||
      die "${tag} is public already, and its files are not those that were checked. It has
${digests}
and should have
${expected}
Do not change them: a registry may have read them. Leave ${tag} as it is and release the next version."
    echo "publish: ${tag} is public already and complete, nothing to do: $(jq --raw-output .html_url <<< "${public}")"
    exit 0
  fi
fi

# 2. A keyring for this run, which nothing else on the machine sees.
work="$(mktemp -d)"
cleanup() {
  gpgconf --homedir "${work}/gnupg" --kill all > /dev/null 2>&1 || true
  rm -rf "${work}"
}
trap cleanup EXIT
export GNUPGHOME="${work}/gnupg"
mkdir -m 700 "${GNUPGHOME}"
(umask 077 && printf '%s' "${PASSPHRASE}" > "${GNUPGHOME}/passphrase")
gpg --batch --quiet --pinentry-mode=loopback --passphrase-file="${GNUPGHOME}/passphrase" --import \
  <<< "${GPG_PRIVATE_KEY}" || die "GPG_PRIVATE_KEY is not a private key gpg can import"
# From here on the files of the keyring are enough, and the compiler has no
# use for the secrets.
unset GPG_PRIVATE_KEY PASSPHRASE

keys="$(gpg --batch --list-secret-keys --with-colons)"
[ "$(grep --count '^sec:' <<< "${keys}")" -eq 1 ] || die "GPG_PRIVATE_KEY has to hold one key, and no more"
IFS=: read -r _ _ bits algorithm _ < <(grep '^sec:' <<< "${keys}")
# 1 is RSA. The Terraform Registry does not read the elliptic curves that gpg
# makes by default.
if [ "${algorithm}" != 1 ] || [ "${bits}" -lt 4096 ]; then
  die "the signing key has to be RSA with at least 4096 bits"
fi
GPG_FINGERPRINT="$(awk -F: '$1 == "fpr" { print $10; exit }' <<< "${keys}")"
export GPG_FINGERPRINT
gpg --batch --quiet --pinentry-mode=loopback --passphrase-file="${GNUPGHOME}/passphrase" \
  --local-user="${GPG_FINGERPRINT}" --output="${work}/trial.sig" --detach-sign "${MANIFEST}" ||
  die "the key ${GPG_FINGERPRINT} cannot sign: PASSPHRASE is not its passphrase, or the key has expired"

# 3. The tag is named because one commit can carry two.
export GORELEASER_CURRENT_TAG="${tag}"
if "${dry_run}"; then
  env -u GITHUB_TOKEN "${GORELEASER:-bin/goreleaser}" release --clean --skip=publish
else
  "${GORELEASER:-bin/goreleaser}" release --clean
fi

# 4. What was built, and what GitHub has of it.
hack/archives.sh check "${version}"
gpg --batch --quiet --trust-model=always --verify "dist/${sums}.sig" "dist/${sums}" ||
  die "the signature of the checksums is not one of the key ${GPG_FINGERPRINT}"
read -r built _ < <(sha256sum "dist/${sums}")
if [ -n "${CHECKED_SUMS:-}" ] && [ "${built}" != "${CHECKED_SUMS}" ]; then
  die "the archives are not the ones that were tried before: their checksum file has the SHA-256 ${built}, not" \
    "${CHECKED_SUMS}. Nothing is public."
fi
if "${dry_run}"; then
  echo "publish: dist/ holds ${tag}, signed by ${GPG_FINGERPRINT}. This was a dry run: nothing was uploaded."
  exit 0
fi

draft="$(releases true)"
[ "$(grep --count . <<< "${draft}")" -eq 1 ] ||
  die "${GITHUB_REPOSITORY} has no draft of ${tag}, or more than one. Delete its drafts and start the job again."
expected="$(
  cd dist
  {
    cat "${sums}"
    sha256sum "${sums}" "${sums}.sig"
  } | sort
)"
found="$(asset_digests "${draft}")"
[ "${found}" = "${expected}" ] || die "the draft of ${tag} does not have the files that were built. It has
${found}
and should have
${expected}
Nothing is public: start the job again, which replaces the draft."

# 5. The one step that cannot be taken back.
latest=true
if [[ "${tag}" == *-* ]]; then latest=false; fi
hack/release.sh notes "${tag}" > "${work}/notes.md"
url="$(GH_TOKEN="${GITHUB_TOKEN}" gh api --method PATCH \
  "repos/${GITHUB_REPOSITORY}/releases/$(jq .id <<< "${draft}")" \
  --field draft=false --raw-field make_latest="${latest}" --field body=@"${work}/notes.md" --jq .html_url)" ||
  die "GitHub did not confirm that ${tag} is public. Start the job again: it looks before it does anything."
echo "publish: ${tag} is public: ${url}"
