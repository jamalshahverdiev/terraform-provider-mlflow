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
| `workspace-invalid-name.json` | `GET /version` with the header `X-MLFLOW-WORKSPACE: UPPER`, which is no name of a workspace; the list of the roles of that workspace is empty for the administrator | 400 | 3.18.1 |
| `temporarily-unavailable.json` | `POST experiments/create` under the auth app while its user database was locked; the experiment existed afterwards | 503 | 3.18.1 |
| `workspaces-disabled.txt` | `GET workspaces`, server without workspaces | 503 | 3.18.1 |
| `missing-route.html` | `GET` of a path the server does not have | 404 | 3.18.1 |
| `method-not-allowed.html` | `DELETE experiments/get` | 405 | 3.18.1 |
| `unauthenticated.txt` | any request without or with wrong credentials, auth app | 401 | 3.18.1 |
| `host-refused.txt` | any API request with a `Host` header the server does not accept, here `mlflow.example.com` | 403 | 3.18.1 |
| `forbidden.txt` | `GET users/get` as a user who is not an administrator | 403 | 3.18.1 |
| `server-info-<release>.json` | `GET server-info` | 200 | as named |
| `server-info-gateway-off.json` | `GET server-info` of a server started with `MLFLOW_ENABLE_AI_GATEWAY=false` | 200 | 3.18.1 |
| `routes-<release>.txt` | no request: the release in the first line and then every route of it, a method and a path to a line, as `hack/mlflow-routes.sh <release>` reads them off its image | | as named |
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
| `workspace-get.json` | `GET /api/3.0/mlflow/workspaces/probe-ws` of a workspace with a description, an artifact root and a trace archival configuration; `POST workspaces` and `PATCH workspaces/<name>` answer with the workspace in the same form | 200 | 3.18.1 |
| `workspace-get-cleared.json` | `PATCH /api/3.0/mlflow/workspaces/probe-ws` with an empty description and an empty artifact root, for that workspace: the root is gone, the description stays as an empty text, and the trace archival configuration is as it was | 200 | 3.18.1 |
| `workspace-get-not-found.json` | `GET /api/3.0/mlflow/workspaces/probe-none`; `PATCH` and `DELETE` of a workspace that does not exist answer in the same words | 404 | 3.18.1 |
| `workspaces-list.json` | `GET /api/3.0/mlflow/workspaces` as an administrator, on a server with the workspace `default` and three more: one with nothing, one with an empty description, and one with a description, an artifact root and a trace archival configuration. A user who is not an administrator gets the workspaces in which it was given a role, in the same form, and `empty.json` when there is none | 200 | 3.18.1 |
| `workspace-artifact-root-refused.json` | `PATCH /api/3.0/mlflow/workspaces/probe-ws` with the artifact root `relative/path`; 3.14.0 and 3.15.2 store such a root | 400 | 3.18.1 |
| `workspace-artifact-root-params.json` | `PATCH /api/3.0/mlflow/workspaces/probe-ws` with the artifact root `/mnt/artifacts;v=1`: a path with params, which the server refuses in the words it has for a root with a fragment | 400 | 3.18.1 |
| `workspace-set-default-conflict.json` | `DELETE /api/3.0/mlflow/workspaces/probe-ws?mode=SET_DEFAULT` of a workspace with a registered model and a gateway secret whose names are taken in the default workspace | 500 | 3.18.1 |
| `workspace-set-default-conflict-3.15.2.json` | the same request for a workspace with a gateway secret whose name is taken in the default workspace: the two older tested releases name every other kind as 3.18.1 does, and this one in the words of the database | 500 | 3.15.2 |
| `workspace-not-empty-deleted-webhook.json` | `DELETE /api/3.0/mlflow/workspaces/probe-ws` of a workspace whose one webhook was deleted, and whose list of webhooks is empty: the server keeps the row and counts it; the same on 3.14.0 and 3.18.1 | 500 | 3.15.2 |
| `workspace-set-default-conflict-deleted-webhook.json` | `DELETE /api/3.0/mlflow/workspaces/probe-ws?mode=SET_DEFAULT` of a workspace whose one webhook was deleted, after a workspace with a deleted webhook of the same name was moved to the default workspace: the server compares the names of webhooks that no list shows; 3.14.0 and 3.15.2 say "names" where this says "resources" | 500 | 3.18.1 |
| `experiments-search.json` | `POST experiments/search` with `max_results` 2 and `view_type` `ALL`, in a workspace with three experiments: one deleted under its name, one deleted under the name a destroy of the provider gives it, and a page token | 200 | 3.18.1 |
| `experiments-search-last.json` | the same search with that page token: the third experiment, which is active, and no token | 200 | 3.18.1 |
| `registered-models-search.json` | `GET registered-models/search?max_results=1` in a workspace with two registered models and a prompt: the first model, and a page token | 200 | 3.18.1 |
| `registered-models-search-last.json` | the same search with that page token: the second model, no token, and no prompt | 200 | 3.18.1 |
| `registered-models-search-prompts.json` | `GET registered-models/search` with the filter ``tags.`mlflow.prompt.is_prompt` = 'true'`` in that workspace: the prompt alone | 200 | 3.18.1 |
| `datasets-search.json` | `POST /api/3.0/mlflow/datasets/search` in a workspace with one evaluation dataset | 200 | 3.18.1 |
| `datasets-search-first.json` | `POST /api/3.0/mlflow/datasets/search` with `max_results` 1 in a workspace with two evaluation datasets: the newer one, and a page token | 200 | 3.18.1 |
| `datasets-search-last.json` | the same search with that page token: the other dataset, and no token | 200 | 3.18.1 |
| `dataset-create.json` | `POST /api/3.0/mlflow/datasets/create` with a name alone, which the tests send to put a dataset into a workspace | 200 | 3.18.1 |
| `gateway-guardrails-list.json` | `GET /api/3.0/mlflow/gateway/guardrails/list?max_results=1` in a workspace with two guardrails: the newer one, and a page token | 200 | 3.18.1 |
| `gateway-guardrails-list-last.json` | the same list with that page token: the other guardrail, and no token | 200 | 3.18.1 |
| `mcp-servers-list.json` | `GET /api/3.0/mlflow/mcp-servers?max_results=1` in a workspace with two MCP servers: the first, and a page token | 200 | 3.18.1 |
| `mcp-servers-list-last.json` | the same list with that page token: the second MCP server, and `null` for the token | 200 | 3.18.1 |
| `mcp-servers-list-empty.json` | `GET /api/3.0/mlflow/mcp-servers` in a workspace without one: an empty list, where the lists of the AI Gateway answer `{}` | 200 | 3.18.1 |
| `mcp-server-create.json` | `POST /api/3.0/mlflow/mcp-servers` with a name alone, which the tests send to put an MCP server into a workspace: the server itself, in no key | 200 | 3.18.1 |
| `skills-list.json` | `GET /api/3.0/mlflow/skills?max_results=1` in a workspace with two skills: the one without an organization, and a page token | 200 | 3.18.1 |
| `skills-list-last.json` | the same list with that page token: the skill of the organization `probe-org`, and `null` for the token | 200 | 3.18.1 |
| `skills-list-empty.json` | `GET /api/3.0/mlflow/skills` in a workspace without one | 200 | 3.18.1 |
| `skill-create.json` | `POST /api/3.0/mlflow/skills` with a name alone, which the tests send to put a skill into a workspace: the skill itself, in no key | 200 | 3.18.1 |
| `roles-list.json` | `GET /api/3.0/mlflow/roles/list?workspace=probe-ws` for a workspace that was just created: the two roles the server makes with it | 200 | 3.18.1 |
| `role-assign.json` | `POST /api/3.0/mlflow/roles/assign` | 200 | 3.18.1 |
| `role-assign-already-exists.json` | `POST /api/3.0/mlflow/roles/assign` for a user who holds the role | 400 | 3.18.1 |
| `role-assign-user-not-found.json` | `POST /api/3.0/mlflow/roles/assign` for a user the server does not have | 404 | 3.18.1 |
| `role-assign-role-not-found.json` | `POST /api/3.0/mlflow/roles/assign` with the id of no role | 404 | 3.18.1 |
| `role-create.json` | `POST /api/3.0/mlflow/roles/create` with a description | 200 | 3.18.1 |
| `role-get.json` | `GET /api/3.0/mlflow/roles/get?role_id=3` of that role with two permissions | 200 | 3.18.1 |
| `role-get-minimal.json` | the same for a role without a description and without permissions; `POST roles/create` answers such a role in the same form | 200 | 3.18.1 |
| `role-update.json` | `PATCH /api/3.0/mlflow/roles/update` with another name and another description | 200 | 3.18.1 |
| `role-update-cleared.json` | `PATCH /api/3.0/mlflow/roles/update` with an empty description: it stays as an empty text, and `GET roles/get` answers in the same form | 200 | 3.18.1 |
| `role-not-found.json` | `GET /api/3.0/mlflow/roles/get?role_id=99999`; every other call that names such a role answers in the same words | 404 | 3.18.1 |
| `role-already-exists.json` | `POST /api/3.0/mlflow/roles/create` with a name that a role of the workspace has | 400 | 3.18.1 |
| `role-already-exists-3.14.0.json` | the same | 400 | 3.14.0 |
| `role-already-exists-postgres-3.14.0.json` | the same, PostgreSQL | 400 | 3.14.0 |
| `role-rename-taken.json` | `PATCH /api/3.0/mlflow/roles/update` with a name that another role of the workspace has | 400 | 3.18.1 |
| `role-workspace-missing.json` | `POST /api/3.0/mlflow/roles/create` for the workspace `probe-none`, which the server does not have; 3.14.0 and 3.15.2 store such a role | 400 | 3.18.1 |
| `role-name-too-long-postgres-3.14.0.json` | `POST /api/3.0/mlflow/roles/create` with a name of 256 characters, PostgreSQL | 400 | 3.14.0 |
| `role-rename-too-long-postgres-3.14.0.json` | `PATCH /api/3.0/mlflow/roles/update` with a name of 256 characters, PostgreSQL | 400 | 3.14.0 |
| `role-assignments-list.json` | `GET /api/3.0/mlflow/roles/users/list?role_id=3` for a role that two users hold | 200 | 3.18.1 |
| `role-assignments-list-empty.json` | the same for a role that nobody holds | 200 | 3.18.1 |
| `role-unassign-not-found.json` | `DELETE /api/3.0/mlflow/roles/unassign` for a user who does not hold the role; a role that does not exist is answered in the same words, and a user that does not exist as in `role-assign-user-not-found.json` | 404 | 3.18.1 |
| `role-permission-add.json` | `POST /api/3.0/mlflow/roles/permissions/add` | 200 | 3.18.1 |
| `role-permission-update.json` | `PATCH /api/3.0/mlflow/roles/permissions/update` | 200 | 3.18.1 |
| `role-permission-already-exists.json` | `POST /api/3.0/mlflow/roles/permissions/add` for a type and a pattern the role has a permission for, with another permission | 400 | 3.18.1 |
| `role-permission-already-exists-3.14.0.json` | the same | 400 | 3.14.0 |
| `role-permission-not-found.json` | `PATCH /api/3.0/mlflow/roles/permissions/update` with the id of no permission; `DELETE roles/permissions/remove` answers in the same words | 404 | 3.18.1 |
| `role-permission-invalid-type.json` | `POST /api/3.0/mlflow/roles/permissions/add` with the type `webhook` | 400 | 3.18.1 |
| `role-permission-invalid-permission.json` | `POST /api/3.0/mlflow/roles/permissions/add` with the type `workspace` and the permission `READ` | 400 | 3.18.1 |
| `role-permission-invalid-pattern.json` | `POST /api/3.0/mlflow/roles/permissions/add` with the type `run` and another pattern than `*` | 400 | 3.18.1 |
| `role-permission-deny-3.14.0.json` | `POST /api/3.0/mlflow/roles/permissions/add` with the permission `DENY`, which 3.18.1 stores | 400 | 3.14.0 |
| `role-permission-pattern-too-long-postgres.json` | `POST /api/3.0/mlflow/roles/permissions/add` with a pattern of 256 characters, PostgreSQL | 400 | 3.18.1 |
| `user-create.json` | `POST /api/2.0/mlflow/users/create` | 200 | 3.18.1 |
| `user-get.json` | `GET users/get?username=probe-user` | 200 | 3.18.1 |
| `user-get-admin.json` | the same after `PATCH users/update-admin` made the user an administrator | 200 | 3.18.1 |
| `user-not-found.json` | `GET users/get` with a name nobody has; the other calls that name such a user answer in the same words | 404 | 3.18.1 |
| `user-already-exists.json` | `POST users/create` with a name in use | 400 | 3.18.1 |
| `user-already-exists-postgres-3.15.2.json` | the same, PostgreSQL | 400 | 3.15.2 |
| `user-password-too-short.json` | `POST users/create` with a password of eleven characters; also the answer of `PATCH users/update-password` with one | 400 | 3.18.1 |
| `user-password-too-short-3.14.0.json` | `POST users/create` with a password of eleven characters | 400 | 3.14.0 |
| `user-name-empty.txt` | `POST users/create` with an empty name | 400 | 3.18.1 |
| `user-name-too-long.json` | `POST users/create` with a name of 256 characters | 400 | 3.18.1 |
| `user-name-too-long-postgres-3.15.2.json` | the same, PostgreSQL | 400 | 3.15.2 |
| `user-own-password.json` | `PATCH users/update-password` for the user that sent it, without its current password | 400 | 3.18.1 |
| `user-delete-self.json` | `DELETE users/delete` for the user that sent it | 400 | 3.18.1 |
| `user-roles-list.json` | `GET /api/3.0/mlflow/users/roles/list?username=probe-user` for a user with the role `user` of the workspace `probe-ws` who created an experiment and a registered model there | 200 | 3.18.1 |
| `user-roles-list-empty.json` | the same for a user without a role and without a permission | 200 | 3.18.1 |
| `user-roles-list-granted.json` | the same for a user with the role `user` of the workspace `probe-ws` who was granted a permission for a registered model and one for every experiment there, and one for an experiment in the workspace `default` | 200 | 3.18.1 |
| `user-permission-already-exists.json` | `POST /api/3.0/mlflow/users/permissions/grant` for a type and a pattern the user holds a permission for in that workspace, with another permission; also the answer for the creator of an object | 400 | 3.18.1 |
| `user-permission-not-found.json` | `POST /api/3.0/mlflow/users/permissions/revoke` for a type and a pattern the user holds no permission for in that workspace | 404 | 3.18.1 |
| `user-permission-workspace-type.json` | `POST /api/3.0/mlflow/users/permissions/grant` with the type `workspace` | 400 | 3.18.1 |
| `user-permission-unsupported-type.json` | `POST /api/3.0/mlflow/users/permissions/grant` with the type `prompt` and the name of one, from a user who is not an administrator and holds `MANAGE` on the workspace | 400 | 3.18.1 |
| `user-permission-pattern-too-long-postgres.json` | `POST /api/3.0/mlflow/users/permissions/grant` with a pattern of 256 characters, PostgreSQL | 400 | 3.18.1 |
| `registered-model-create.json` | `POST registered-models/create` with a description and two tags, one of them empty | 200 | 3.18.1 |
| `registered-model-get.json` | `GET registered-models/get` of that model | 200 | 3.18.1 |
| `registered-model-get-minimal.json` | `GET registered-models/get` of a model with nothing but its name; also the answer of `PATCH registered-models/update` that clears a description | 200 | 3.18.1 |
| `registered-model-get-versions.json` | `GET registered-models/get` of a model with three versions and two aliases | 200 | 3.18.1 |
| `registered-model-get-stages.json` | the same after `POST model-versions/transition-stage` put version 1 in `Production` and version 3 in `Archived`: `latest_versions` holds the newest version of each stage | 200 | 3.18.1 |
| `registered-model-get-dangling-alias-3.14.0.json` | `GET registered-models/get` after `DELETE model-versions/delete` of version 2, to which the alias `champion` pointed; 3.15.2 answers the same, and 3.18.1 no longer lists the alias | 200 | 3.14.0 |
| `registered-model-get-prompt.json` | `GET registered-models/get` of a model created with the tag `mlflow.prompt.is_prompt` | 200 | 3.18.1 |
| `registered-model-update.json` | `PATCH registered-models/update` with another description | 200 | 3.18.1 |
| `registered-model-rename.json` | `POST registered-models/rename` | 200 | 3.18.1 |
| `registered-model-not-found.json` | `GET registered-models/get` with a name nothing holds; update, rename, delete, set-tag, delete-tag and `DELETE registered-models/alias` answer a missing model in the same words | 404 | 3.18.1 |
| `registered-model-already-exists.json` | `POST registered-models/create` with a name a model holds | 400 | 3.18.1 |
| `registered-model-already-exists-prompt.json` | `POST registered-models/create` with a name a prompt holds; the same for a holder whose prompt tag has the value `false` | 400 | 3.18.1 |
| `registered-model-rename-taken.json` | `POST registered-models/rename` onto a name in use, by a model or by a prompt | 400 | 3.18.1 |
| `registered-model-rename-taken-postgres.json` | the same, PostgreSQL | 400 | 3.18.1 |
| `registered-model-rename-taken-postgres-3.14.0.json` | the same, PostgreSQL | 400 | 3.14.0 |
| `registered-model-invalid-name.json` | `POST registered-models/create` with the name `a/b` | 400 | 3.18.1 |
| `registered-model-name-256-postgres.json` | `POST registered-models/create` with a name of 256 characters, auth app, PostgreSQL; the model existed afterwards | 400 | 3.18.1 |
| `registered-model-rename-256-postgres.json` | `POST registered-models/rename` to a name of 256 characters, auth app, PostgreSQL; the model had its new name afterwards | 400 | 3.18.1 |
| `registered-model-rename-257-postgres.json` | `POST registered-models/rename` to a name of 257 characters, PostgreSQL; the model kept its name | 400 | 3.18.1 |
| `registered-model-description-too-long-postgres.json` | `PATCH registered-models/update` with a description of 5001 characters, PostgreSQL | 400 | 3.18.1 |
| `registered-model-rename-user-granted.json` | `POST registered-models/rename` to a name that a user holds a permission for directly, auth app; 3.14.0 and 3.15.2 rename the model and then answer `BAD_REQUEST` with the words of the database | 400 | 3.18.1 |
| `registered-model-rename-granted.json` | `POST registered-models/rename` while a role holds a permission on exactly the name of the model, auth app; 3.14.0 and 3.15.2 rename the model and leave the permission with the old name | 400 | 3.18.1 |
| `registered-model-delete-granted.json` | `DELETE registered-models/delete` in the same situation; 3.14.0 and 3.15.2 delete the model and keep the permission | 400 | 3.18.1 |
| `registered-model-alias-version-not-found.json` | `POST registered-models/alias` for a version the model does not have | 404 | 3.18.1 |
| `registered-model-alias-model-not-found.json` | `POST registered-models/alias` for a model that does not exist: the same words as for a version | 404 | 3.18.1 |
| `registered-model-alias-invalid-name.json` | `POST registered-models/alias` with the alias `with space` | 400 | 3.18.1 |
| `model-version-create.json` | `POST model-versions/create` with the source `s3://bucket/path/model` and no run | 200 | 3.18.1 |
| `model-version-get.json` | `GET model-versions/get` | 200 | 3.18.1 |
| `model-version-not-found.json` | `GET model-versions/get` of a version the model does not have; also for a deleted version, for a model that does not exist, and the answer of a second `DELETE model-versions/delete` | 404 | 3.18.1 |
| `webhook-create.json` | `POST webhooks` with a description, two events and a secret; `GET webhooks/<id>` answers the same. The events come back sorted, and nothing says that there is a secret | 200 | 3.18.1 |
| `webhook-get-minimal.json` | `GET webhooks/<id>` of a webhook without a description | 200 | 3.18.1 |
| `webhook-update.json` | `PATCH webhooks/<id>` with every setting | 200 | 3.18.1 |
| `webhook-list.json` | `GET webhooks?max_results=1` on a server with two webhooks | 200 | 3.18.1 |
| `webhook-list-last.json` | the same with the `page_token` of `webhook-list.json` | 200 | 3.18.1 |
| `webhook-not-found.json` | `GET webhooks/<id>` with an id nothing has; `PATCH`, `DELETE` and `POST webhooks/<id>/test` answer in the same words, and so does a webhook of another workspace | 404 | 3.18.1 |
| `webhook-invalid-scheme.json` | `POST webhooks` with the URL `ftp://example.com`, on a server that allows `http` and `https` | 400 | 3.18.1 |
| `webhook-invalid-event.json` | `POST webhooks` with the entity `REGISTERED_MODEL` and the action `UPDATED` | 400 | 3.18.1 |
| `webhook-unknown-event.html` | `POST webhooks` with the entity `NOTHING`; also with an action the server does not know, and with a name in lower case | 500 | 3.18.1 |
| `webhook-url-too-long-postgres.json` | `POST webhooks` with a URL of 501 characters, PostgreSQL | 400 | 3.18.1 |
| `webhook-secret-unreadable.json` | `GET webhooks/<id>` of a webhook with a secret, after a restart of a server without `MLFLOW_WEBHOOK_SECRET_ENCRYPTION_KEY`; `PATCH`, `DELETE`, the test and the list answer the same | 500 | 3.18.1 |
| `webhook-test.json` | `POST webhooks/<id>/test`, delivered | 200 | 3.18.1 |
| `webhook-test-failed.json` | `POST webhooks/<id>/test` of a webhook whose address nothing listens at, after seven seconds | 200 | 3.18.1 |
| `gateway-secret-create.json` | `POST /api/3.0/mlflow/gateway/secrets/create` with a provider, a value of two keys and an `auth_config`; `GET gateway/secrets/get` answers the same. The value comes back as `masked_values`: the first three and the last four characters of each | 200 | 3.18.1 |
| `gateway-secret-get-minimal.json` | `GET gateway/secrets/get` of a secret without a provider and an `auth_config`, whose one value has five characters | 200 | 3.18.1 |
| `gateway-secret-get-without-value.json` | `GET gateway/secrets/get` of a secret that was created with `"secret_value": {}` and an `auth_config` of two keys, as for a way to log in that has no credentials; the create answers the same. There is no `masked_values` | 200 | 3.18.1 |
| `gateway-secret-update.json` | `POST gateway/secrets/update` of the first secret with a value of one other key and an `auth_config` of one key: both maps are replaced as a whole | 200 | 3.18.1 |
| `gateway-secret-list.json` | `GET gateway/secrets/list` on a server with these two secrets | 200 | 3.18.1 |
| `gateway-secret-not-found.json` | `GET gateway/secrets/get` with an id nothing has; `POST gateway/secrets/update` and `DELETE gateway/secrets/delete` answer in the same words, and so do `POST gateway/model-definitions/create` and `update` for a `secret_id` nothing has | 404 | 3.18.1 |
| `gateway-secret-already-exists.json` | `POST gateway/secrets/create` with a name in use | 400 | 3.18.1 |
| `gateway-secret-api-base-refused.json` | `POST gateway/secrets/update` with the `auth_config` `{"api_base": "http://example.com/v1"}`; 3.14.0, 3.15.2 and 3.16.1 store it | 400 | 3.18.1 |
| `gateway-secret-name-too-long-postgres.json` | `POST gateway/secrets/create` with a name of 256 characters, PostgreSQL | 400 | 3.18.1 |
| `gateway-model-definition-create.json` | `POST gateway/model-definitions/create`; `GET gateway/model-definitions/get` answers the same | 200 | 3.18.1 |
| `gateway-model-definition-update.json` | `POST gateway/model-definitions/update` with another name, secret, provider and model name | 200 | 3.18.1 |
| `gateway-model-definition-get-without-secret.json` | `GET gateway/model-definitions/get` after `DELETE gateway/secrets/delete` of the secret it used, which the server did not refuse | 200 | 3.18.1 |
| `gateway-model-definition-list.json` | `GET gateway/model-definitions/list?secret_id=<id>` for a secret that two model definitions use | 200 | 3.18.1 |
| `gateway-model-definition-not-found.json` | `GET gateway/model-definitions/get` with an id nothing has; `POST gateway/model-definitions/update` and `DELETE gateway/model-definitions/delete` answer in the same words | 404 | 3.18.1 |
| `gateway-model-definition-already-exists.json` | `POST gateway/model-definitions/create` with a name in use; `POST gateway/model-definitions/update` to such a name answers in the same words | 400 | 3.18.1 |
| `gateway-model-definition-in-use.json` | `DELETE gateway/model-definitions/delete` of a model definition that an endpoint uses | 500 | 3.18.1 |
| `gateway-model-definition-name-too-long-postgres.json` | `POST gateway/model-definitions/create` with a name of 256 characters, PostgreSQL | 400 | 3.18.1 |
| `gateway-endpoint-create.json` | `POST gateway/endpoints/create` with three models, two of them `PRIMARY` with the weights 0.7 and 0.3 and one `FALLBACK`, a routing strategy, a fallback configuration, usage tracking and an experiment | 200 | 3.18.1 |
| `gateway-endpoint-get.json` | `GET gateway/endpoints/get` of that endpoint after two calls of `POST gateway/endpoints/set-tag`, one of them with an empty value | 200 | 3.18.1 |
| `gateway-endpoint-get-minimal.json` | `GET gateway/endpoints/get` of an endpoint with one model and `usage_tracking` `false` and nothing else; `POST gateway/endpoints/create` answered the same, and so does `GET gateway/endpoints/get?name=`, which 3.14.0 and 3.15.2 answer as a request without an `endpoint_id` | 200 | 3.18.1 |
| `gateway-endpoint-update.json` | `POST gateway/endpoints/update` of the first endpoint with another name and one model with the weight 0.3333333333333333, and no `fallback_config`: the weight comes back as a 32-bit float and the fallback configuration as an empty object | 200 | 3.18.1 |
| `gateway-endpoint-get-detached.json` | `GET gateway/endpoints/get` of the second endpoint after `POST gateway/endpoints/models/detach` of its one model | 200 | 3.18.1 |
| `gateway-endpoint-list.json` | `GET gateway/endpoints/list` on a server with these two endpoints | 200 | 3.18.1 |
| `gateway-endpoint-not-found.json` | `GET gateway/endpoints/get` with an id nothing has; `POST gateway/endpoints/update`, `set-tag` and `models/detach` and `DELETE gateway/endpoints/delete` and `delete-tag` answer in the same words, and so do `POST gateway/budgets/create` and `update` for a `target_value` nothing has | 404 | 3.18.1 |
| `gateway-endpoint-name-taken.json` | `POST gateway/endpoints/create` with a name in use | 400 | 3.18.1 |
| `gateway-endpoint-name-taken-postgres.json` | the same, PostgreSQL | 400 | 3.18.1 |
| `gateway-endpoint-name-taken-postgres-3.14.0.json` | the same, PostgreSQL | 400 | 3.14.0 |
| `gateway-endpoint-rename-taken.json` | `POST gateway/endpoints/update` with a name another endpoint holds | 400 | 3.18.1 |
| `gateway-endpoint-rename-taken-postgres.json` | the same, PostgreSQL | 400 | 3.18.1 |
| `gateway-endpoint-name-too-long-postgres.json` | `POST gateway/endpoints/create` with a name of 256 characters, PostgreSQL | 400 | 3.18.1 |
| `gateway-endpoint-invalid-name.json` | `POST gateway/endpoints/create` with the name `probe endpoint` | 400 | 3.18.1 |
| `gateway-endpoint-model-definition-not-found.json` | `POST gateway/endpoints/create` with a `model_definition_id` nothing has | 404 | 3.18.1 |
| `gateway-endpoint-update-model-definition-not-found.json` | `POST gateway/endpoints/update` with such a `model_definition_id`: other words than the create has | 404 | 3.18.1 |
| `gateway-endpoint-model-twice.json` | `POST gateway/endpoints/create` with one model definition twice as `PRIMARY` | 400 | 3.18.1 |
| `gateway-endpoint-experiment-not-found.json` | `POST gateway/endpoints/create` with an `experiment_id` nothing has | 400 | 3.18.1 |
| `gateway-endpoint-experiment-not-found-postgres.json` | the same, PostgreSQL | 400 | 3.18.1 |
| `gateway-endpoint-tag-too-long-postgres.json` | `POST gateway/endpoints/set-tag` with a key of 251 characters, PostgreSQL | 400 | 3.18.1 |
| `gateway-endpoint-model-not-attached.json` | `POST gateway/endpoints/models/detach` of a model definition the endpoint does not route to | 404 | 3.18.1 |
| `gateway-endpoint-invocation.json` | `POST /gateway/probe-minimal/mlflow/invocations`, for an endpoint whose secret has the receiver of the test servers as its `api_base`: the answer of the receiver, as the server passes it on | 200 | 3.18.1 |
| `gateway-endpoint-invocation-not-found.json` | `POST /gateway/probe-nobody/mlflow/invocations`: the gateway answers in a shape of its own, which is not the one of MLflow's API | 404 | 3.18.1 |
| `gateway-budget-policy-create.json` | `POST gateway/budgets/create` with the scope `GLOBAL`; `GET gateway/budgets/get` answers the same | 200 | 3.18.1 |
| `gateway-budget-policy-create-endpoint.json` | `POST gateway/budgets/create` with the scope `ENDPOINT` and the id of the first endpoint as `target_value` | 200 | 3.18.1 |
| `gateway-budget-policy-update.json` | `POST gateway/budgets/update` of the first policy with another amount, duration, scope and action | 200 | 3.18.1 |
| `gateway-budget-policy-list.json` | `GET gateway/budgets/list?max_results=1` on a server with these two policies | 200 | 3.18.1 |
| `gateway-budget-policy-list-last.json` | the same with the `page_token` of `gateway-budget-policy-list.json` | 200 | 3.18.1 |
| `gateway-budget-policy-not-found.json` | `GET gateway/budgets/get` with an id nothing has; `POST gateway/budgets/update` and `DELETE gateway/budgets/delete` answer in the same words | 404 | 3.18.1 |
| `gateway-budget-policy-invalid-scope.json` | `POST gateway/budgets/create` with the scope `NOPE`; 3.14.0 answers the scope `ENDPOINT` in the same words, and 3.14.0 and 3.15.2 the scope `USER` | 400 | 3.18.1 |
| `gateway-budget-policy-user-scope-without-auth.json` | `POST gateway/budgets/create` with the scope `USER`, server without the auth app | 400 | 3.18.1 |
| `gateway-budget-policy-target-refused.json` | `POST gateway/budgets/create` with the scope `GLOBAL` and a `target_value`; 3.15.2 answers without the words "or USER", and 3.14.0 with a success and no target | 400 | 3.18.1 |
| `gateway-disabled.json` | every route under `/api/3.0/mlflow/gateway/` on a server started with `MLFLOW_ENABLE_AI_GATEWAY=false`, with whatever method and body: recorded with thirteen calls about secrets, model definitions and endpoints | 501 | 3.18.1 |

`DELETE /api/3.0/mlflow/workspaces/<name>` answers 204 without a body, so
there is no file for it.

The calls about workspaces were sent to 3.14.0, 3.15.2 and 3.18.1, on SQLite and
on PostgreSQL, with the same answers but for what the rows above say and for two
things. A name with two hyphens in a row is refused before 3.16.0, with a 400
that quotes a pattern. And before 3.16.0 the basic-auth app does not check who
reads, changes or deletes a single workspace: every user gets the answers of an
administrator. From 3.16.0 on a user who is not one gets `forbidden.txt` for
every `PATCH` and `DELETE`, and for the `GET` of a workspace without a role in
it, whether the workspace exists or not. On 3.16.0, 3.16.1 and 3.17.0 a holder
of a role in the workspace gets it for that `GET` too, and from 3.18.0 on the
workspace. Creating one is `forbidden.txt` for such
a user on every release. The list of the workspaces is refused to nobody: sent
to 3.14.0, 3.15.2, 3.16.0, 3.17.0, 3.18.0 and 3.18.1, it has every workspace for
an administrator, sorted by name, and for every other user the workspaces in
which somebody gave it a role, each with its description and its artifact root
as `workspaces-list.json` has them, also on the releases that refuse such a user
the `GET` of one of them. A user who holds nothing in a workspace but
permissions of its own, in a role `__user_<id>__`, is not shown that workspace.
A workspace that is not empty is refused with
`invalid-state.json`, which names the first table that has a row: registered
models, then experiments, evaluation datasets, webhooks, the tables of the AI
Gateway, and what else the release keeps in a workspace. The three searches
answer `{}`, which is `empty.json`, when they find nothing, and so does the list
of the guardrails.

The list of the guardrails has the same form on 3.14.0, 3.15.2 and 3.18.1. MCP
servers have routes from 3.15.0 on and skills from 3.18.0 on, read off the routes
of 3.14.0, 3.15.0, 3.17.2 and 3.18.0: an older release answers either with
`missing-route.html`, and the provider does not ask it.

The writes of the model registry that return nothing (set-tag, delete-tag,
setting and deleting an alias, deleting a model or a version) answer `{}`,
which is `empty.json`. Each `DELETE` of the registry takes its parameters
from a JSON body: sent in the query, they are answered as missing.

Under the auth app a user who is not an administrator gets `forbidden.txt`
for every write to a model it does not own, and for a write to a model that
does not exist. For `GET model-versions/get` of a model that does not exist
such a user gets `model-version-not-found.json` from 3.14.0 and 3.15.2 and
`forbidden.txt` from 3.18.1.

The calls about users were sent to 3.14.0, 3.15.2 and 3.18.1, on SQLite and on
PostgreSQL, with the same answers but for what the rows above say and for three
things. The two older releases answer a name that is taken with the statement of
the database after MLflow's own sentence, as in `user-already-exists-3.14.0.json`.
The two older releases have no limit of their own for a name: SQLite stores one
of 256 characters, and PostgreSQL refuses it as
`user-name-too-long-postgres-3.15.2.json` shows. And they hold a password to its
twelve characters when a user is created and at no other time: `PATCH
users/update-password` stores a shorter one, an empty one included, where 3.18.1
answers `user-password-too-short.json`. A password and a name are counted in
characters, and a name is stored and compared as it is sent, white space
included. `PATCH users/update-password`, `PATCH users/update-admin` and `DELETE
users/delete` answer `{}`, which is `empty.json`.

Under the auth app a user who is not an administrator gets `forbidden.txt` for
every call about another user, the read and the list of its roles included, and
for a user that does not exist; it reads itself, and changes its own password
with the current one. A holder of `MANAGE` on a workspace is the one exception:
`POST users/create` answers it with a success, on every release, and it can
neither read nor delete the user it made. Deleting a user removes the roles it
was given and the roles `__user_<id>__` in which the server keeps its direct
permissions; what the user created stays, and so does a budget policy for its
name. SQLite gives the id of the newest user to the next one when that user is
deleted, and PostgreSQL gives no id twice.

The calls about roles and their permissions were sent to 3.14.0, 3.15.2, 3.16.0,
3.16.1, 3.17.0, 3.18.0 and 3.18.1 on SQLite, with and without workspaces, and to
3.14.0 and 3.18.1 on PostgreSQL. The forms of the answers are the same on all of
them. What differs:

- Before 3.18.0 a name that is taken, and a second permission for a type and a
  pattern, is answered with the words of the database after MLflow's own
  sentence, as in `role-already-exists-3.14.0.json`. The rename onto a name that
  is taken is answered in MLflow's own words on every release.
- Before 3.18.0 a server with workspaces stores a role for a workspace it does
  not have, where 3.18.0 answers `role-workspace-missing.json`. A server without
  workspaces stores the workspace of a role as any text, on every release.
- Before 3.18.0 a role has no limit of the server's own: SQLite stores a name of
  256 characters and a description of 1025, and PostgreSQL refuses both, as
  `role-name-too-long-postgres-3.14.0.json` shows, in a column of 255 and one of
  1024 characters. From 3.18.0 on the server holds a name to 255 characters and
  a description to 1024, and refuses a NUL character in a name. The pattern of a
  permission is in a column of 255 characters on every release, which no release
  checks itself: `role-permission-pattern-too-long-postgres.json`.
- The types of a permission: 3.14.0 has `experiment`, `gateway_endpoint`,
  `gateway_model_definition`, `gateway_secret`, `prompt`, `registered_model`,
  `scorer` and `workspace`; `mcp_server` is there from 3.15.0 on, read in the
  source of 3.15.0 and seen on 3.15.2; from 3.17.0 on, seen on 3.17.0 itself and
  not on 3.16.1, also `assessment`, `logged_model`, `mcp_server_version`,
  `prompt_version`, `registered_model_version`, `review_queue`, `run`,
  `scorer_version` and `trace`, each of which takes the pattern `*` and no
  other; and from 3.18.0 on `skill`. The answer to a type the release does not
  have lists the ones it has, as `role-permission-invalid-type.json` does.
- The permission `DENY` is there from 3.17.0 on, seen on 3.17.0 itself and not
  on 3.16.1. `NO_PERMISSIONS` is a word every release knows and none stores for
  a role. A `workspace` takes `USE` and `MANAGE` and no other, and a `skill`
  takes no `USE`.
- From 3.18.0 on, seen on 3.18.0 itself and not on 3.17.0 and absent from the
  source of 3.17.2, the pattern of an `experiment` is `*` or what Python reads as
  an integer, and is stored as that integer: `077`, ` 78`, `+5` and `1_0` are
  stored as `77`, `78`, `5` and `10`, and any other text is a 400. So is the
  part of a `scorer` pattern in front of its first `/`. A `skill` takes `*`, a
  name without a `/`, or `@organization/name`. Before, every pattern but that
  of a `workspace` is stored as it is sent, an empty one included.

`DELETE roles/delete` and `DELETE roles/permissions/remove` answer `{}`, which is
`empty.json`, and take their id in a JSON body or in the query.

Under the auth app, on every one of those releases, the calls about a role and
its permissions are answered to an administrator and to a user who holds
`MANAGE` on the workspace of the role through a role of its own; such a user
gets `forbidden.txt` for a role of another workspace and for a role or a
permission that does not exist. A user with any other role in the workspace
reads its roles (`roles/get`, `roles/list?workspace=`, `roles/permissions/list`)
and gets `forbidden.txt` for everything else, the list of the holders of a role
included. A user without a role in the workspace gets it for every call. The
list of every role, without a workspace, is for an administrator alone. The
workspace header selects nothing on these routes: with the header of a
workspace the server does not have they answer `workspace-not-found.json`, and
on a server without workspaces `feature-disabled.json`, as every route does.

The calls that give a role to a user and take it away, and those that grant a
permission to a single user and revoke it, were sent to 3.14.0, 3.15.2, 3.16.0,
3.16.1, 3.17.0, 3.18.0 and 3.18.1 on SQLite, with and without workspaces, and
the grant of a pattern that is too long to 3.18.1 on PostgreSQL. `DELETE
roles/unassign`, `POST users/permissions/grant` and `POST
users/permissions/revoke` answer `{}` and a line break; the tests replay
`empty.json` for them. The forms of the answers are the same on all seven
releases. What differs is who is answered with `forbidden.txt`, and from which
release on a grant takes a type or a permission:

- A grant with a type or a permission that the release does not have is answered
  as `role-permission-invalid-type.json` and `role-permission-deny-3.14.0.json`
  show for a role: the two calls share their lists, but for the type
  `workspace`, which every release answers a grant with
  `user-permission-workspace-type.json`. A grant for a type that takes `*` alone
  is answered as `role-permission-invalid-pattern.json`.
- From 3.18.0 on a grant stores the id of an experiment as the number it is, as
  the call for a role does, and stores a text that is no number as it is, which
  the call for a role refuses.
- A user who is not an administrator and holds `MANAGE` on a workspace is
  answered `forbidden.txt` for a grant on an object that does not exist, on a
  server with workspaces on every release; for every object of a type before
  3.17.0 with workspaces, and on 3.14.0 without them. For every prompt and every
  scorer such a user gets `user-permission-unsupported-type.json` before 3.17.0,
  and for one prompt by its name on every release.
- Such a user gets `forbidden.txt` for the roles of a user who holds nothing in
  its workspace, and for one that does not exist, where an administrator gets
  `user-roles-list-empty.json` and `user-not-found.json`.

The calls about webhooks were sent to 3.14.0, 3.15.2, 3.16.0 and 3.18.1, with
the same answers but for one thing: before 3.16.0 a `PATCH` with an empty
description or an empty secret answers 200 and keeps both, and a `PATCH`
without a status sets the webhook to `ACTIVE`. Under the auth app every call
about a webhook, the list included, is answered with `forbidden.txt` to a user
who is not an administrator, on every release.

The calls about gateway secrets, model definitions, endpoints and budget policies
were sent to 3.14.0, 3.15.2 and 3.18.1, with the same answers but for what the
rows above say and for three things. The order
of the keys of `masked_values` is not stable. The messages of PostgreSQL differ
as described below. And a server before 3.17.0 neither checks an `api_base` nor
takes an `auth_config` away: there `{"api_base": ""}` is stored as it is, where
a server from 3.17.0 on drops the empty address and stores what is left of the
map, also when that is nothing. Both were seen on 3.16.1 and on 3.17.0, which
are the last release of the one kind and the first of the other.
The writes of the gateway that return nothing, which are its deletes and the
calls about the tags and the models of an endpoint, answer `{}`, which is
`empty.json`, and so does a list without an entry. The server returns the
models of an endpoint in the order of the request on SQLite and in another one
on PostgreSQL. Each
delete takes its id from a JSON body: sent in the query, it is answered as
missing. Under the auth app a user who is not an administrator gets
`forbidden.txt` for every write to a secret or a model definition of somebody
else, for a model definition that names the secret of somebody else, and for the
delete of what does not exist; on a server with workspaces also for every read
of those. The same holds for an endpoint and the model definitions it names. A
budget policy is another matter: such a user reads and lists them, and gets
`forbidden.txt` for every create, update and delete.

The servers label the plain-text and the HTML answers alike as
`text/html; charset=utf-8`, the version at `GET /version` included. The one
exception is the answer of the host check, which is `text/plain`.

The messages MLflow passes on from PostgreSQL differ between the releases:
3.14.0 and 3.15.2 use a driver that sets the statement off with an empty
line, 3.18.1 one that does not. The client cuts both before the statement.

`routes-<release>.txt` is no answer. It is the list of the routes a server of
that release has, without authentication, with the basic-auth app or with
workspaces, written by `hack/mlflow-routes.sh`, which asks the MLflow of the
image for them and starts no server. `routes_test.go` holds every request the
client sends to the list of each tested release. The first line names the
release, `# MLflow <release>`, as the MLflow of the image names itself, and the
tests hold it to the name of the file. A value in a path is written
`<name>`, and `<path:name>` when it takes the rest of the path. The list does
not say what a route answers, and a route is in it also when a setting of the
server switches it off.

The password hashes in `user-already-exists-3.14.0.json`,
`user-already-exists-postgres-3.15.2.json` and
`user-name-too-long-postgres-3.15.2.json` belong to throwaway accounts of a
test server, with the password of the test above them. The files are kept
because they show why the client cuts such a message before the statement. For
the same reason
`gateway-secret-name-too-long-postgres.json` is kept as it came: its statement
has the start of the encrypted form of a value that was the word `short`, under
the passphrase of the test servers.
