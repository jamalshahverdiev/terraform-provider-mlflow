#!/usr/bin/env bash
# Prints the routes that an MLflow server of one release serves: a first line
# that names the release, `# MLflow <release>`, and then a method and a path
# to a line, sorted, the same on every run.
#
#   hack/mlflow-routes.sh <release> > internal/client/testdata/routes-<release>.txt
#
# The release is asked itself. Its image, the one the test servers run, has
# MLflow installed, and hack/mlflow-routes.py builds there the application
# that `mlflow server` would serve, for each kind of test server, and prints
# what it routes. No server is started and the container has no network. The
# MLflow of the image says which release it is, and the list of another
# release than the one that was asked for is refused: a list that is recorded
# under a wrong name would be believed.
#
# The list has every route of a server without authentication, of one with
# the basic-auth app and of one with workspaces, under any of them: the
# tracking API, the model registry, the webhooks, the AI Gateway, users, roles
# and workspaces, the routes of the UI among them. It cannot tell what a route
# answers: one that is listed may be switched off by a setting of the server,
# as the AI Gateway can be, and may take other parameters than before. That
# is what the acceptance tests are for.
set -euo pipefail

usage() {
  echo "usage: $0 <release>, for example $0 3.18.1" >&2
  exit 2
}

if [ "$#" -ne 1 ]; then
  usage
fi
release="$1"
# The release becomes the tag of an image. Whoever calls this may have it
# from a service outside, so it is three numbers and nothing else.
if ! [[ "${release}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "\"${release}\" is no release of MLflow: three numbers with periods between them, such as 3.18.1" >&2
  exit 2
fi

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
image="ghcr.io/mlflow/mlflow:v${release}-full"

# The program goes in through the standard input, so that nothing of the
# repository has to be mounted into the container.
if ! listed="$(docker run --rm --interactive --network none "${image}" \
  sh -c 'cat > /tmp/routes.py && python /tmp/routes.py "$1"' routes "${release}" < "${root}/hack/mlflow-routes.py")"; then
  echo "MLflow ${release} did not list its routes (image ${image})" >&2
  exit 1
fi

empty() {
  echo "MLflow ${release} listed no routes" >&2
  exit 1
}

[ -n "${listed}" ] || empty
# The first line is the release the MLflow of the image says it is.
named="${listed%%$'\n'*}"
if [ "${named}" != "# MLflow ${release}" ]; then
  echo "the image ${image} did not say that its routes are those of MLflow ${release}: its list starts with \"${named}\"" >&2
  exit 1
fi
routes="${listed#"${named}"}"
routes="${routes#$'\n'}"
[ -n "${routes}" ] || empty
# What every release has. A list without them was not read off a server.
for route in "GET /health" "GET /version"; do
  if ! grep --quiet --line-regexp --fixed-strings -- "${route}" <<< "${routes}"; then
    echo "the routes of MLflow ${release} do not have ${route}, which every release has; the list is not one of a server" >&2
    exit 1
  fi
done

printf '%s\n' "${named}" "${routes}"
