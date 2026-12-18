#!/usr/bin/env bash
# Looks at the newest release of MLflow, which is newer than the tested ones
# on the day it comes out. .github/workflows/upstream.yml runs it every day.
#
#   hack/mlflow-upstream.sh release   print the newest full release of MLflow that has an image
#   hack/mlflow-upstream.sh routes    fail when the client calls a route that this release does not have
#
# The release is asked of the package index, where MLflow publishes first,
# and has to have the image the test servers run, which is where its routes
# are read. Both are asked as anybody may ask them: without a token and
# without a login. Needs curl, jq, docker and go.
#
# UPSTREAM_INDEX is the address that is asked for the releases.
set -euo pipefail

INDEX="${UPSTREAM_INDEX:-https://pypi.org/pypi/mlflow/json}"
# How many of the newest releases are asked for their image. The image of a
# release follows the package within hours; a release without one for longer
# is not what the check is to stop at.
CANDIDATES=5

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${root}"

die() {
  echo "upstream: $*" >&2
  exit 1
}

usage() {
  echo "usage: $0 release | routes" >&2
  exit 2
}

# The test that holds the client to the routes of a release that is not a
# tested one: the one test of the client that reads the list this script
# writes. A test of the repository holds the name to that.
ROUTES_TEST=TestEveryRouteOfTheClientIsOneTheNewestReleaseServes

# newest prints the newest full release of MLflow that has an image.
newest() {
  local index answer releases release image inspected
  index="$(curl --silent --show-error --fail --location --max-time 30 "${INDEX}")" ||
    die "the package index did not answer for the releases of MLflow (${INDEX})"
  # Every release with a file that was not withdrawn. Whatever the index
  # says is a text from outside: only a line of three numbers with periods
  # between them goes on, which is a full release and can be nothing else,
  # neither a pre-release nor a command.
  answer="$(jq --raw-output '.releases | to_entries[] | select(any(.value[]; .yanked | not)) | .key' \
    <<< "${index}" 2> /dev/null)" || die "the answer of the package index is not the list of releases it used to be"
  releases="$(grep --extended-regexp --line-regexp '[0-9]+\.[0-9]+\.[0-9]+' <<< "${answer}" |
    sort --version-sort --reverse | head --lines "${CANDIDATES}")" || true
  [ -n "${releases}" ] || die "the package index lists no full release of MLflow"

  while IFS= read -r release; do
    image="ghcr.io/mlflow/mlflow:v${release}-full"
    if inspected="$(docker manifest inspect "${image}" 2>&1)"; then
      echo "${release}"
      return
    fi
    # Only "there is no such image" lets the next release be asked for. Any
    # other failure says nothing about the image, and an older release must
    # not pass for the newest because the registry did not answer.
    grep --quiet --ignore-case --extended-regexp 'manifest unknown|no such manifest' <<< "${inspected}" ||
      die "the registry did not say whether ${image} exists: ${inspected}"
    echo "upstream: MLflow ${release} has no image yet (${image})" >&2
  done <<< "${releases}"
  die "none of the newest releases of MLflow has an image: $(tr '\n' ' ' <<< "${releases}")"
}

command="${1:-}"
shift || true

case "${command}" in
  release)
    [ "$#" -eq 0 ] || usage
    newest
    ;;
  routes)
    [ "$#" -eq 0 ] || usage
    release="$(newest)"
    echo "upstream: the newest release of MLflow with an image is ${release}"
    work="$(mktemp -d)"
    trap 'rm -rf "${work}"' EXIT
    hack/mlflow-routes.sh "${release}" > "${work}/routes"
    # Every line but the first, which names the release.
    count="$(($(wc --lines < "${work}/routes") - 1))"
    echo "upstream: MLflow ${release} serves ${count} routes"
    # -v, because the result is read: `go test` is as content with a test
    # that was skipped, or that its selection did not find, as with one that
    # passed.
    output="$(UPSTREAM_RELEASE="${release}" UPSTREAM_ROUTES="${work}/routes" \
      go test ./internal/client -run "^${ROUTES_TEST}\$" -count=1 -v 2>&1)" || {
      echo "${output}"
      die "the client calls a route that MLflow ${release} does not serve, or the comparison failed"
    }
    echo "${output}"
    grep --quiet --line-regexp --extended-regexp -- "--- PASS: ${ROUTES_TEST} \([0-9.]+s\)" <<< "${output}" ||
      die "the test ${ROUTES_TEST} did not run, so the routes of MLflow ${release} were compared with nothing"
    # A test that passed has not compared for that alone: one that reads no
    # list, or another list, passes too. So the test says what it held the
    # client to, and this is the release and the number of routes that were
    # written above, with no request of the client left without a route.
    compared="MLflow ${release//./\\.} serves ${count} routes; 0 of the [1-9][0-9]* requests the client sends have none among them"
    grep --quiet --extended-regexp -- "^ +[a-z_]+\.go:[0-9]+: ${compared}\$" <<< "${output}" ||
      die "the test ${ROUTES_TEST} did not say that it compared the ${count} routes of MLflow ${release} with what the client sends"
    echo "upstream: MLflow ${release} serves every route the client calls"
    ;;
  *)
    usage
    ;;
esac
