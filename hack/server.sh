#!/usr/bin/env bash
# Starts and stops the MLflow servers the acceptance tests run against.
#
#   hack/server.sh up [service...]     start (default: plain auth authws) and wait until healthy
#   hack/server.sh down                stop and remove them
#   hack/server.sh logs [service...]   show their logs
#
# MLFLOW_VERSION selects the release (for example 3.18.1). COMPOSE_PROJECT_NAME
# and the *_PORT variables of test/server/compose.yaml allow several sets side
# by side.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
compose=(docker compose --file "${root}/test/server/compose.yaml")

command="${1:-}"
shift || true

case "${command}" in
  up)
    : "${MLFLOW_VERSION:?set MLFLOW_VERSION, for example 3.18.1}"
    services=("$@")
    if [ "${#services[@]}" -eq 0 ]; then
      services=(plain auth authws)
    fi
    profile=()
    for service in "${services[@]}"; do
      if [ "${service}" = "authws-pg" ]; then
        profile=(--profile pg)
      fi
    done
    "${compose[@]}" "${profile[@]}" up --detach --wait --wait-timeout "${SERVER_WAIT_SECONDS:-120}" "${services[@]}"
    ;;
  down)
    MLFLOW_VERSION="${MLFLOW_VERSION:-0}" "${compose[@]}" --profile pg down --volumes --remove-orphans
    ;;
  logs)
    MLFLOW_VERSION="${MLFLOW_VERSION:-0}" "${compose[@]}" --profile pg logs "$@"
    ;;
  *)
    echo "usage: $0 up [service...] | down | logs [service...]" >&2
    exit 2
    ;;
esac
