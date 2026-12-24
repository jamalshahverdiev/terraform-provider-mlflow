---
page_title: "Authentication"
subcategory: ""
description: |-
  How the provider logs in to an MLflow server: the basic-auth app, a token or extra headers for a proxy, and TLS.
---

# Authentication

How the provider has to log in depends on what stands in front of the MLflow
server. Whatever applies, the
[`mlflow_server`](../data-sources/server.md) data source shows the result: whether
the server runs the basic-auth app, which user the provider is, and whether
that user is an administrator.

## No authentication

A server started without `--app-name basic-auth` and without a proxy accepts
every request. The provider needs only the address:

```terraform
provider "mlflow" {
  tracking_uri = "http://mlflow.internal:5000"
}
```

## MLflow's basic-auth app

A server started with `--app-name basic-auth` asks for a user and a password
with every request:

```terraform
provider "mlflow" {
  tracking_uri = "https://mlflow.example.com"
  username     = "terraform"
  password     = var.mlflow_password
}
```

Or keep both out of the configuration and export what MLflow's own client
reads:

```shell
export MLFLOW_TRACKING_URI=https://mlflow.example.com
export MLFLOW_TRACKING_USERNAME=terraform
export MLFLOW_TRACKING_PASSWORD=...
```

MLflow's client can also keep them in the file `~/.mlflow/credentials`. The provider
does not read that file.

Whatever way the password takes, declare its variable with `ephemeral = true`:
a saved plan holds the value of any other variable. [Secrets](secrets.md) has
more on this.

The user does not have to be an administrator.
[Compatibility](compatibility.md#without-administrator-rights) lists what a user
who is not one can manage.

The users of the server are objects the provider manages, with
[`mlflow_user`](../resources/user.md), and the user it logs in as can be one of
them. Its password stays outside of that resource: the provider changes neither
the password nor the administrator rights of its own user, and does not delete
it.

The basic-auth app does not accept tokens. A `token` sent to it is refused
like a missing password.

## A token

For a server behind an authenticating proxy, or with a custom
`authorization_function`, that accepts Bearer tokens:

```terraform
provider "mlflow" {
  tracking_uri = "https://mlflow.example.com"
  token        = var.mlflow_token
}
```

The token is sent as `Authorization: Bearer <token>`. It can also come from
`MLFLOW_TRACKING_TOKEN`. `token` cannot be combined with `username` or
`password` in the provider block. When the environment holds a user, a
password and a token, the user and the password are used, as MLflow's own
client does.

## Extra headers for a proxy

A proxy that wants something other than `Authorization`, such as an API key
or the service token of an access gateway, gets it through `headers`:

```terraform
provider "mlflow" {
  tracking_uri = "https://mlflow.example.com"
  headers = {
    "CF-Access-Client-Id"     = var.access_client_id
    "CF-Access-Client-Secret" = var.access_client_secret
  }
}
```

The headers go out with every request. The provider does not follow a
redirect to another host, so they are never sent anywhere else. `headers` and
the credentials above can be combined when the proxy and MLflow each ask for
their own. A `User-Agent` among the headers replaces the provider's own, for
a proxy that lets only known agents through. The headers the provider writes
itself, `Authorization` and `Content-Type` among them, are refused here.

If the proxy answers the provider with a login page or with a redirect to
one, the provider stops with an error that says so: a proxy that logs people
in through a browser needs a token or a header for programs.

## TLS

For a server whose certificate comes from a private authority, name the
authority's certificate:

```terraform
provider "mlflow" {
  tracking_uri = "https://mlflow.internal"
  ca_cert_file = "/etc/ssl/private-ca.pem"
}
```

For mutual TLS, add a client certificate. Certificate and key may be two
files, or one file that holds both, which is what MLflow's own client expects
in `MLFLOW_TRACKING_CLIENT_CERT_PATH`:

```terraform
provider "mlflow" {
  tracking_uri     = "https://mlflow.internal"
  ca_cert_file     = "/etc/ssl/private-ca.pem"
  client_cert_file = "/etc/ssl/terraform.pem"
  client_key_file  = "/etc/ssl/terraform-key.pem"
}
```

`insecure_skip_verify = true` switches the verification of the server's
certificate off. The credentials then travel to whoever answers; use it for a
throwaway server only.

## When it fails

| The error says | What it means |
|---|---|
| `authentication failed ... asks for credentials and the provider has none` | The server runs the basic-auth app, or a proxy wants credentials, and neither the provider block nor the environment has any. |
| `authentication failed ... rejected the password of user` | The user or the password is wrong. |
| `authentication failed ... rejected the token` | The server does not accept this token. MLflow's basic-auth app accepts none. With `auth_cache_ttl_seconds` in its configuration the app answers a token with `HTTP 500` and an error page instead, and the error names no token. |
| `redirects to another address` or `an HTML page ... instead of MLflow's answer` | A proxy in front of MLflow answered instead of MLflow, usually to send a browser to a login page. |
| `refuses requests addressed to the host` | MLflow checks the host name a request is addressed to and, unless told otherwise, accepts only `localhost` and private network addresses. A server reached by a DNS name has to be started with `--allowed-hosts` or `MLFLOW_SERVER_ALLOWED_HOSTS`, naming the host of `tracking_uri` with its port if it has one. The list replaces the defaults. |
| `does not answer like an MLflow server` | `tracking_uri` points somewhere else, or lacks the server's `--static-prefix`. Or a proxy refused the request: the end of the message has its status and its answer, and what has to be checked is the `token` or the `headers`. |
| `tls: failed to verify certificate` | The certificate of the server is not from an authority this machine trusts, or not for this host name. For a private authority set `ca_cert_file`, as under [TLS](#tls). |
| `the provider does not send a write on to another address` | The server redirects the request, usually from `http` to `https`. Set `tracking_uri` to the address it redirects to. |
