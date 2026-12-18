"""Prints the routes of the MLflow release this interpreter has installed.

hack/mlflow-routes.sh runs it inside the image of a release, with the release
it expects there. It builds the application as `mlflow server` does, once for
each kind of server the provider is tested against, and asks it for its
routes: nothing is started and nothing is read out of a source file.

The first line names the release, as the installed MLflow names itself:

    # MLflow 3.18.1

Every other line is a method and a path, such as

    GET /api/2.0/mlflow/webhooks/<webhook_id>

A part of the path that the server takes as a value is written as Flask writes
it, also for a route of FastAPI: `<name>` for a value within one segment,
`<path:name>` for one that takes the rest of the path. The paths are those of a server without a static prefix.
"""

import os
import re
import subprocess
import sys
import tempfile
from importlib.metadata import entry_points

# The kinds of server, as test/server/compose.yaml starts them: the name of
# the app that `mlflow server --app-name` is given, and whether the server
# runs with workspaces. The list of a release is what any of them serves.
KINDS = {
    "plain": ("", False),
    "auth": ("basic-auth", False),
    "authws": ("basic-auth", True),
}

# The argument with which this program starts itself for one kind of server.
ONE_KIND = "--kind"

# A line of the list: a method, a space and a path.
ROUTE = re.compile(r"[A-Z]+ /\S*")

# What every request is answered for besides the one it names. No client
# sends either on purpose, and Flask adds both to every route.
IMPLIED = {"HEAD", "OPTIONS"}


def application(app_name):
    """Returns the application `mlflow server` would hand to uvicorn."""
    if not app_name:
        from mlflow.server.fastapi_app import app

        return app
    found = [entry for entry in entry_points(group="mlflow.app") if entry.name == app_name]
    if not found:
        sys.exit(f"this MLflow has no app {app_name!r}")
    return found[0].load()()


def flask_routes(app):
    for rule in app.url_map.iter_rules():
        for method in rule.methods - IMPLIED:
            yield method, rule.rule


# A value in the path of a FastAPI route: `{name}`, or `{name:path}` for one
# that takes the rest of the path.
PARAMETER = re.compile(r"\{(\w+)(?::(\w+))?\}")


def fastapi_pattern(path):
    """Writes the path of a FastAPI route as Flask would."""

    def as_flask(match):
        name, converter = match.groups()
        return f"<path:{name}>" if converter == "path" else f"<{name}>"

    return PARAMETER.sub(as_flask, path)


def entries(app):
    """Yields the routes of a FastAPI application, one entry for each.

    An older FastAPI copies the routes of a router into the application that
    includes it. A newer one keeps the router as one entry, which is asked
    here for the routes behind it, with the prefix it was included under.
    """
    for route in app.routes:
        behind = getattr(route, "effective_route_contexts", None)
        if behind is None:
            yield route
            continue
        for context in behind():
            yield getattr(context, "starlette_route", None) or context


def routes(app, prefix=""):
    """Yields every route of an application and of what is mounted in it.

    An entry that is none of the kinds known here ends the run: a list that
    leaves out what it cannot read would say that a route is gone.
    """
    if hasattr(app, "url_map"):
        yield from flask_routes(app)
        return
    for entry in entries(app):
        path = prefix + (getattr(entry, "path", None) or "")
        methods = getattr(entry, "methods", None)
        mounted = getattr(entry, "app", None)
        kind = type(getattr(entry, "original_route", entry)).__name__
        if methods:
            for method in set(methods) - IMPLIED:
                yield method, fastapi_pattern(path)
        elif "WebSocket" in kind:
            # No request of the provider is a WebSocket.
            continue
        elif kind == "Mount" and mounted is not None:
            # The Flask application is mounted behind a wrapper that speaks WSGI.
            inner = getattr(mounted, "app", mounted)
            if not hasattr(inner, "url_map") and not hasattr(inner, "routes"):
                sys.exit(f"what is mounted at {path!r} is a {type(inner).__name__}, which has no routes to list")
            yield from routes(inner, path.rstrip("/"))
        else:
            sys.exit(f"the application has an entry of the kind {kind} at {path!r}, which this script cannot read")


def one_kind(kind):
    app_name, workspaces = KINDS[kind]
    for method, path in sorted(set(routes(application(app_name)))):
        print(method, path)
    if workspaces:
        # Said here so that a release that renames the setting is noticed:
        # the list would then be the one of a server without workspaces.
        from mlflow.environment_variables import MLFLOW_ENABLE_WORKSPACES

        if not MLFLOW_ENABLE_WORKSPACES.get():
            sys.exit("this MLflow does not read MLFLOW_ENABLE_WORKSPACES")


def installed(release):
    """Returns the release of the installed MLflow, which has to be the one asked for.

    The tag of an image is a name that somebody gave it. A list that is
    recorded under a release says what that release serves only when the
    MLflow that was asked says that it is that release.
    """
    from mlflow.version import VERSION

    if VERSION != release:
        sys.exit(f"this is MLflow {VERSION}, and the routes of MLflow {release} were asked for")
    return VERSION


def every_kind(script, release):
    release = installed(release)
    found = set()
    for kind, (_, workspaces) in KINDS.items():
        with tempfile.TemporaryDirectory() as directory:
            environment = dict(
                os.environ,
                # What `mlflow server` sets before it starts uvicorn, which is
                # how the app of a plugin knows to return a FastAPI application.
                _MLFLOW_SGI_NAME="uvicorn",
                # The auth app asks for both before it builds anything. Its
                # database is in the directory that goes away with this run.
                MLFLOW_FLASK_SERVER_SECRET_KEY="routes",
                MLFLOW_AUTH_ADMIN_PASSWORD="routes-admin-password",
                MLFLOW_BACKEND_STORE_URI=f"sqlite:///{directory}/mlflow.db",
                MLFLOW_ENABLE_WORKSPACES="true" if workspaces else "false",
            )
            # A process of its own for each kind: the auth app adds its routes
            # to the one Flask application of the module.
            done = subprocess.run(
                [sys.executable, script, ONE_KIND, kind],
                cwd=directory,
                env=environment,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
                check=False,
            )
        if done.returncode != 0:
            sys.stderr.write(done.stderr)
            sys.exit(f"MLflow could not build the application of a server of the kind {kind!r}")
        lines = set(done.stdout.splitlines())
        if not lines:
            sys.exit(f"the application of a server of the kind {kind!r} has no routes")
        # Whatever MLflow prints while it builds the application is no route.
        for line in lines:
            if not ROUTE.fullmatch(line):
                sys.exit(f"a server of the kind {kind!r} printed {line!r}, which is no route")
        found |= lines
    print(f"# MLflow {release}")
    for line in sorted(found):
        print(line)


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[1] == ONE_KIND:
        one_kind(sys.argv[2])
    elif len(sys.argv) == 2:
        every_kind(os.path.abspath(sys.argv[0]), sys.argv[1])
    else:
        sys.exit("usage: mlflow-routes.py <release>, as hack/mlflow-routes.sh runs it")
