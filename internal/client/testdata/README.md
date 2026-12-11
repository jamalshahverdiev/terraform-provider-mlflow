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
| `workspace-not-found.json` | any API call with the header of a workspace that does not exist | 404 | 3.18.1 |
| `temporarily-unavailable.json` | `POST experiments/create` under the auth app while its user database was locked; the experiment existed afterwards | 503 | 3.18.1 |
| `workspaces-disabled.txt` | `GET workspaces`, server without workspaces | 503 | 3.18.1 |
| `missing-route.html` | `GET` of a path the server does not have | 404 | 3.18.1 |
| `method-not-allowed.html` | `DELETE experiments/get` | 405 | 3.18.1 |
| `unauthenticated.txt` | any request without or with wrong credentials, auth app | 401 | 3.18.1 |
| `host-refused.txt` | any API request with a `Host` header the server does not accept, here `mlflow.example.com` | 403 | 3.18.1 |
| `forbidden.txt` | `GET users/get` as a user who is not an administrator | 403 | 3.18.1 |
| `server-info-<release>.json` | `GET server-info` | 200 | as named |
| `users-current.json` | `GET users/current` as the administrator, auth app | 200 | 3.18.1 |

The servers label the plain-text and the HTML answers alike as
`text/html; charset=utf-8`, the version at `GET /version` included. The one
exception is the answer of the host check, which is `text/plain`.

The password hash in `user-already-exists-3.14.0.json` belongs to a
throwaway account of a test server. The file is kept because it shows why
the client cuts such a message before the statement.
