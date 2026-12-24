#!/usr/bin/env bash
# Starts and stops the MLflow servers the acceptance tests run against.
#
#   hack/server.sh up [service...]     start (default: plain auth authws authws-pg) and wait until healthy
#                                      (the receiver of their webhooks starts with any of them)
#   hack/server.sh down                stop and remove them
#   hack/server.sh logs [service...]   show their logs
#   hack/server.sh gc <service> <id>   remove a deleted experiment for good, as `mlflow gc` does on a real server
#
# MLFLOW_VERSION selects the release (for example 3.18.1). COMPOSE_PROJECT_NAME
# and the *_PORT variables of test/server/compose.yaml allow several sets side
# by side.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
compose=(docker compose --file "${root}/test/server/compose.yaml")

usage() {
  echo "usage: $0 up [service...] | down | logs [service...] | gc <service> <experiment id>" >&2
  exit 2
}

command="${1:-}"
shift || true

case "${command}" in
  up)
    : "${MLFLOW_VERSION:?set MLFLOW_VERSION, for example 3.18.1}"
    services=("$@")
    if [ "${#services[@]}" -eq 0 ]; then
      services=(plain auth authws authws-pg)
    fi
    profile=()
    for service in "${services[@]}"; do
      if [ "${service}" = "authws-pg" ]; then
        profile=(--profile pg)
      fi
    done
    "${compose[@]}" "${profile[@]}" up --detach --wait --wait-timeout "${SERVER_WAIT_SECONDS:-120}" "${services[@]}"
    ;;
  gc)
    service="${1:-}"
    experiment="${2:-}"
    if [ -z "${service}" ] || [ -z "${experiment}" ] || [ "$#" -ne 2 ]; then
      usage
    fi
    # `mlflow gc` opens the database itself and asks the running server to
    # remove the artifacts, so it needs both addresses as the server of
    # test/server/compose.yaml has them, and on a server with the auth app
    # the administrator of test/server/basic_auth.ini.
    #
    # On a server with workspaces it is told its workspace, the default one,
    # where the tests have their experiments removed. The option is what
    # makes the command open the database as one with workspaces: without
    # it, the command refuses to start while a single experiment is in
    # another workspace, such as one that a test of a run before left.
    store=sqlite:////data/mlflow.db
    address=http://127.0.0.1:5000
    login=(--env MLFLOW_TRACKING_USERNAME=admin --env MLFLOW_TRACKING_PASSWORD=admin-password-1234)
    workspace=()
    case "${service}" in
      plain) login=() ;;
      auth) ;;
      authws)
        address="${address}/mlflow"
        workspace=(--workspace default)
        ;;
      authws-pg)
        store=postgresql://mlflow:mlflow-test@postgres:5432/mlflow
        workspace=(--workspace default)
        ;;
      *) usage ;;
    esac
    # With --experiment-ids it removes that experiment, which has to be
    # deleted, and also every deleted run of every other experiment, of its
    # workspace where the server has workspaces.
    MLFLOW_VERSION="${MLFLOW_VERSION:-0}" "${compose[@]}" --profile pg exec --no-TTY ${login[@]+"${login[@]}"} \
      "${service}" mlflow gc --backend-store-uri "${store}" --tracking-uri "${address}" \
      --experiment-ids "${experiment}" ${workspace[@]+"${workspace[@]}"}
    ;;
  down)
    MLFLOW_VERSION="${MLFLOW_VERSION:-0}" "${compose[@]}" --profile pg down --volumes --remove-orphans
    ;;
  logs)
    MLFLOW_VERSION="${MLFLOW_VERSION:-0}" "${compose[@]}" --profile pg logs "$@"
    ;;
  *)
    usage
    ;;
esac
