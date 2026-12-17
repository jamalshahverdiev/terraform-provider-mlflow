#!/usr/bin/env bash
# Runs the acceptance tests against the MLflow test servers, with Terraform
# or with OpenTofu.
#
#   hack/testacc.sh <terraform|tofu> [go test arguments...]
#
# The servers have to be running (hack/server.sh up). MLFLOW_VERSION has to
# name their release and MLFLOW_ACC_SERVERS which of them this run has
# (default: plain,auth,authws,authws-pg): the tests fail, and do not skip, when a
# server that was declared is missing or is not what its name says. `make
# testacc` sets both.
#
# TF_CLI_VERSION, when set, is the release the CLI has to be. A lane of the
# workflow matrix sets it, so that the lane cannot run another release than
# its name says.
set -euo pipefail

# The oldest CLI releases the provider supports. A test holds these two
# lines to the workflow matrix and to the docs.
TERRAFORM_FLOOR=1.17.1
TOFU_FLOOR=1.13.9

# Every test server. A run with all of them and without arguments for
# `go test` is a run of the whole suite.
ALL_SERVERS=plain,auth,authws,authws-pg

# The number of acceptance tests, subtests included, that pass in a run of
# the whole suite. `go test` is as content with tests that were skipped as
# with tests that passed, so the run is counted: with another number, or
# with a single skip, it fails. Change the number together with the tests.
ACCEPTANCE_TESTS=366

usage() {
  echo "usage: $0 <terraform|tofu> [go test arguments...]" >&2
  exit 2
}

cli="${1:-}"
shift || true
case "${cli}" in
  terraform) floor="${TERRAFORM_FLOOR}" ;;
  tofu) floor="${TOFU_FLOOR}" ;;
  *) usage ;;
esac

: "${MLFLOW_VERSION:?set MLFLOW_VERSION to the release of the running test servers, for example 3.18.1}"

cli_path="$(command -v "${cli}")" || {
  echo "${cli} is not installed" >&2
  exit 1
}
# Both CLIs print their own version first, as "Terraform v1.2.3" or
# "OpenTofu v1.2.3".
cli_version="$("${cli_path}" version | sed -n '1s/^[A-Za-z]* v\([0-9][0-9.]*\).*/\1/p')"
if [ -z "${cli_version}" ]; then
  echo "cannot read the version of ${cli_path}" >&2
  exit 1
fi
oldest="$(printf '%s\n%s\n' "${floor}" "${cli_version}" | sort --version-sort | head -n 1)"
if [ "${oldest}" != "${floor}" ]; then
  echo "${cli} ${cli_version} is older than ${floor}, the oldest release the provider supports" >&2
  exit 1
fi
if [ -n "${TF_CLI_VERSION:-}" ] && [ "${cli_version}" != "${TF_CLI_VERSION}" ]; then
  echo "${cli_path} is ${cli} ${cli_version}, and this run is declared as ${cli} ${TF_CLI_VERSION}" >&2
  exit 1
fi

export TF_ACC=1
export TF_ACC_TERRAFORM_PATH="${cli_path}"
if [ "${cli}" = "tofu" ]; then
  # OpenTofu resolves a provider without a source to its own registry, and
  # the test framework has to offer the provider under the same address.
  export TF_ACC_PROVIDER_HOST=registry.opentofu.org
fi

export MLFLOW_ACC_SERVERS="${MLFLOW_ACC_SERVERS:-${ALL_SERVERS}}"
export MLFLOW_ACC_PLAIN_URL="http://127.0.0.1:${PLAIN_PORT:-5001}"
export MLFLOW_ACC_AUTH_URL="http://127.0.0.1:${AUTH_PORT:-5002}"
# The static prefix test/server/compose.yaml starts this server with.
export MLFLOW_ACC_AUTHWS_URL="http://127.0.0.1:${AUTHWS_PORT:-5003}/mlflow"
export MLFLOW_ACC_AUTHWS_PG_URL="http://127.0.0.1:${AUTHWS_PG_PORT:-5004}"
# Where the tests read what the servers delivered to webhooks. It starts
# with any of the servers and is none of them.
export MLFLOW_ACC_RECEIVER_URL="http://127.0.0.1:${RECEIVER_PORT:-5005}"

# The provider reads the variables of MLflow's own client. What a
# developer's shell holds for another server must not leak into the tests.
unset MLFLOW_TRACKING_URI MLFLOW_TRACKING_USERNAME MLFLOW_TRACKING_PASSWORD MLFLOW_TRACKING_TOKEN \
  MLFLOW_WORKSPACE MLFLOW_TRACKING_SERVER_CERT_PATH MLFLOW_TRACKING_CLIENT_CERT_PATH MLFLOW_TRACKING_INSECURE_TLS

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${root}"

echo "acceptance tests: MLflow ${MLFLOW_VERSION} (${MLFLOW_ACC_SERVERS}), ${cli} ${cli_version}"

# What the run has to show for itself, checked by internal/acctest/tally
# from the output of the tests. A run of a part of the suite only has to
# pass something.
checks=()
if [ "$#" -eq 0 ] && [ "${MLFLOW_ACC_SERVERS}" = "${ALL_SERVERS}" ]; then
  checks=(-passed "${ACCEPTANCE_TESTS}" -no-skips)
else
  echo "a run of a part of the suite: the number of tests is not checked"
fi

# -count=1 because the result depends on the servers, which the test cache
# cannot see. With pipefail the run fails when either side of the pipe does.
go test ./... -run '^TestAcc' -count=1 -timeout 30m -json "$@" |
  go run ./internal/acctest/tally ${checks[@]+"${checks[@]}"}
