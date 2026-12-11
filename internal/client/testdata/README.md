# Answers of real MLflow servers

Every file here is the body of an answer a test server gave, byte for byte.
The unit tests replay them, so the client is tested against what MLflow
sends and not against what its source suggests.

| File | Request | Status | Release |
|---|---|---|---|
| `not-found.json` | `GET experiments/get` with an id that does not exist | 404 | 3.18.1 |
| `already-exists.json` | `POST experiments/create` with a name in use | 400 | 3.18.1 |
| `user-already-exists-3.14.0.json` | `POST users/create` with a name in use | 400 | 3.14.0 |
| `bad-parameter.json` | `GET experiments/get?experiment_id=abc` | 400 | 3.18.1 |
| `invalid-state.json` | `DELETE workspaces/<name>` of a workspace that holds an experiment | 500 | 3.18.1 |
| `feature-disabled.json` | any API call with a workspace header, server without workspaces | 500 | 3.18.1 |
| `workspace-not-found.json` | any request with the header of a workspace that does not exist, `GET /version` included, from any user | 404 | 3.18.1 |
| `temporarily-unavailable.json` | `POST experiments/create` under the auth app while its user database was locked; the experiment existed afterwards | 503 | 3.18.1 |
| `workspaces-disabled.txt` | `GET workspaces`, server without workspaces | 503 | 3.18.1 |
| `missing-route.html` | `GET` of a path the server does not have | 404 | 3.18.1 |
| `method-not-allowed.html` | `DELETE experiments/get` | 405 | 3.18.1 |
| `unauthenticated.txt` | any request without or with wrong credentials, auth app | 401 | 3.18.1 |
| `host-refused.txt` | any API request with a `Host` header the server does not accept, here `mlflow.example.com` | 403 | 3.18.1 |
| `forbidden.txt` | `GET users/get` as a user who is not an administrator | 403 | 3.18.1 |
| `server-info-<release>.json` | `GET server-info` | 200 | as named |
| `users-current.json` | `GET users/current` as the administrator, auth app | 200 | 3.18.1 |
| `experiment-create.json` | `POST experiments/create` | 200 | 3.18.1 |
| `experiment-get.json` | `GET experiments/get` of an experiment with two tags, one of them empty, and an artifact location of its own | 200 | 3.18.1 |
| `experiment-get-no-tags.json` | `GET experiments/get` of an experiment without tags | 200 | 3.18.1 |
| `experiment-get-deleted.json` | `GET experiments/get` after `POST experiments/delete` | 200 | 3.18.1 |
| `experiment-get-workspace.json` | `GET experiments/get` with the header of the workspace `probe-ws`, server with workspaces | 200 | 3.18.1 |
| `experiment-get-by-name-not-found.json` | `GET experiments/get-by-name` with a name nothing holds | 404 | 3.18.1 |
| `experiment-artifact-location-with-workspaces.json` | `POST experiments/create` with an `artifact_location`, server with workspaces | 400 | 3.18.1 |
| `experiment-already-exists-postgres.json` | `POST experiments/create` with a name in use, PostgreSQL | 400 | 3.18.1 |
| `experiment-rename-taken.json` | `POST experiments/update` with a name another experiment holds | 400 | 3.18.1 |
| `experiment-rename-taken-postgres.json` | the same, PostgreSQL | 400 | 3.18.1 |
| `experiment-rename-taken-postgres-3.14.0.json` | the same, PostgreSQL | 400 | 3.14.0 |
| `experiment-name-too-long-postgres.json` | `POST experiments/create` with a name of 257 characters, PostgreSQL | 400 | 3.18.1 |
| `experiment-rename-deleted.json` | `POST experiments/update` of a deleted experiment | 500 | 3.18.1 |
| `experiment-tag-not-found.json` | `POST experiments/delete-experiment-tag` with a key the experiment does not have | 404 | 3.18.1 |
| `experiment-tag-on-deleted.json` | `POST experiments/set-experiment-tag` for a deleted experiment | 400 | 3.18.1 |
| `experiment-tag-value-too-long-3.14.0.json` | `POST experiments/set-experiment-tag` with a value of 5001 characters, which 3.18.1 accepts | 400 | 3.14.0 |
| `empty.json` | a write without a result, here `POST experiments/set-experiment-tag`, also `POST runs/delete`; also a search that finds nothing | 200 | 3.18.1 |
| `runs-create.json` | `POST runs/create` | 200 | 3.18.1 |
| `runs-search-one.json` | `POST runs/search` with `max_results` 1 in an experiment with one run | 200 | 3.18.1 |
| `runs-search-deleted.json` | `POST runs/search` with `max_results` 1 and `run_view_type` `ALL` in an experiment whose only run was deleted with `POST runs/delete` | 200 | 3.18.1 |
| `logged-models-create.json` | `POST logged-models` with nothing but the `experiment_id` | 200 | 3.18.1 |
| `logged-models-search-one.json` | `POST logged-models/search` with `max_results` 1 in an experiment with one logged model and no run; 3.14.0 answers in the same shape | 200 | 3.18.1 |
| `traces-create.json` | `POST /api/3.0/mlflow/traces` | 200 | 3.18.1 |
| `traces-search-one.json` | `POST /api/3.0/mlflow/traces/search` with `max_results` 1 in an experiment with one trace | 200 | 3.18.1 |
| `traces-search-one-3.14.0.json` | the same; this release adds a page token although there is no second trace | 200 | 3.14.0 |
| `workspace-create.json` | `POST /api/3.0/mlflow/workspaces` | 201 | 3.18.1 |
| `workspace-already-exists.json` | `POST /api/3.0/mlflow/workspaces` with a name in use | 400 | 3.18.1 |

`DELETE /api/3.0/mlflow/workspaces/<name>` answers 204 without a body, so
there is no file for it.

The servers label the plain-text and the HTML answers alike as
`text/html; charset=utf-8`, the version at `GET /version` included. The one
exception is the answer of the host check, which is `text/plain`.

The messages MLflow passes on from PostgreSQL differ between the releases:
3.14.0 and 3.15.2 use a driver that sets the statement off with an empty
line, 3.18.1 one that does not. The client cuts both before the statement.

The password hash in `user-already-exists-3.14.0.json` belongs to a
throwaway account of a test server. The file is kept because it shows why
the client cuts such a message before the statement.
