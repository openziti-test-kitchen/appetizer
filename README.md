# OpenZiti Appetizer Demo

This project contains the source for the https://appetizer.openziti.io demo. The demo is currently deployed
into an AWS Fargate environment and has a port exposed so the "underlay" server can listen and deliver
identities for people to use with the appetizer demo.

## Requirements

This project requires a working knowledge of go, basic git knowledge, basic terminal commands

## Environment Variables

| Variable | Required | Default | Description |
|---|---|---|---|
| `OPENZITI_CTRL` | yes | | URL of the OpenZiti controller (e.g. `https://localhost:1280`) |
| `OPENZITI_USER` | yes | | Admin username for the controller |
| `OPENZITI_PWD` | yes | | Admin password for the controller |
| `OPENZITI_DEMO_INSTANCE` | no | hostname | Instance name used to namespace services. Set to `prod` to use unprefixed service names. |
| `OPENZITI_RECREATE_NETWORK` | no | `true` | When `true`, recreates the OpenZiti network config on startup. Set to `false` to skip recreation and reuse existing config. |
| `OPENZITI_BROWSER_CTRL` | no | `OPENZITI_CTRL` | Controller URL for the browser client, published to the page by `/meta`. Set it only when browsers reach the client API at a different hostname than sdk clients. See [The Browser (WASM) Client](#the-browser-wasm-client). |

## Running the server locally

First, start an OpenZiti overlay using the ziti cli quickstart: `ziti edge quickstart` or use whatever
OpenZiti overlay you like.

After ziti is running you can run the underlay and overlay servers using a command like:

#### From Bash
```bash
OPENZITI_USER="admin" \
OPENZITI_PWD="admin" \
OPENZITI_CTRL="https://localhost:1280" \
OPENZITI_DEMO_INSTANCE="prod" \
go run ./main.go
```
#### From Powershell
```powershell
$env:OPENZITI_USER="admin"
$env:OPENZITI_PWD="admin"
$env:OPENZITI_CTRL="https://localhost:1280"
$env:OPENZITI_DEMO_INSTANCE="prod"
go run .\main.go
```

## Running with Docker Compose

The `docker-compose.yml` file spins up a full local stack: a ziti quickstart controller and an appetizer
instance named `local`, available at http://localhost:18000.

```bash
docker compose up
```

The controller runs inside Docker under the hostname `quickstart`. Clients running on the host need to
resolve that name, so add this line to `/etc/hosts` (Linux/macOS) or
`C:\Windows\System32\drivers\etc\hosts` (Windows) before running any client:

```
127.0.0.1 quickstart
```

Without this, clients will fail with an error like:
```
could not retrieve token URL certificate: could not contact remote server [https://quickstart:1280]
```

Once the stack is up and `/etc/hosts` is set, run a client against the `local`-namespaced services:

```bash
go run clients/reflect.go local_reflectService <your-jwt-file>
```

## The Browser (WASM) Client

Alongside the command line clients there's a second implementation of the reflect client: a web app that runs
the OpenZiti golang sdk compiled to WebAssembly. It gets a throwaway identity, dials the reflect service and
exchanges messages entirely from the page. No tunneler, no agent, no browser extension.

* `clients/wasm/main.go` - the go program. It publishes a promise-based API on `globalThis.zitiWasm`:
  `setHandlers`, `connectWithPassword`, `send`, `services`, `disconnect`.
* `http_content/wasm/` - the page that drives it (`index.html`, `app.js`, `wasm.css`).
* `clients/wasm/devserver` - optional; serves the page from the working tree against a remote appetizer.

### Building it

```bash
./buildWasm.sh
```

That compiles `./clients/wasm` for `js/wasm` into `http_content/wasm/appetizer.wasm`, writes a gzipped copy
next to it, and copies `wasm_exec.js` out of your `GOROOT`. All three are build artifacts and are gitignored.
`publishContainer.sh` runs it before building the image.

The binary is around 50mb uncompressed and 8mb gzipped, so the static file handler in `static/` serves the
`.gz` copy to any browser that accepts gzip. Build before starting the server, or the page will report that it
could not load `appetizer.wasm`.

Once built, the app is at http://localhost:18000/wasm/ and is linked from the landing page.

### Pointing it at a controller

The page is told which controller to use by `/meta`, because it cannot work it out for itself: a
username/password credential carries no controller address, unlike an enrolled identity, whose `ztAPI` field
would have named one.

By default that is `OPENZITI_CTRL`, the controller the appetizer already manages, which is the right answer
whenever the same hostname also serves browsers - it needs a publicly trusted certificate and permissive CORS
to do so.

Set `OPENZITI_BROWSER_CTRL` when browsers reach the client API somewhere other than `OPENZITI_CTRL` - for
instance where a publicly trusted hostname is placed in front of the client API and the sdk-facing hostname
presents a ziti-signed certificate a browser will reject. That address cannot be discovered: a controller
advertises only the sdk-facing hostname in its `/version` response, even when reached through another one, so
it has to be configured. The page also accepts `?ctrl=<url>` to try one without a redeploy.

### Working on it against a remote appetizer

`clients/wasm/devserver` serves `http_content` from the working tree and proxies `/sample-updb` and `/meta` to
an appetizer running elsewhere, so the page and the wasm module can be iterated on without a local overlay:

```bash
./buildWasm.sh
OPENZITI_BROWSER_CTRL="https://<browser-reachable-controller>" go run ./clients/wasm/devserver
# http://localhost:18001/wasm/
```

Those endpoints are proxied rather than fetched cross-origin because an appetizer sends no CORS headers.
`OPENZITI_APPETIZER_URL` chooses the upstream instance (default `https://appetizer.openziti.io`) and
`OPENZITI_DEVSERVER_PORT` the listen port. The upstream instance must be new enough to serve `/sample-updb`.

### Choosing a credential

A browser can use any credential that travels in the request itself, and cannot use one that has to be
presented during the TLS handshake. That rules out exactly one option and leaves two:

* **Certificate identities do not work from a page.** OpenZiti certificate authentication is **mutual TLS**,
  and no JavaScript api can attach a client certificate to a request, so authentication fails with
  `INVALID_AUTH`. Installing the certificate in the browser's own store is not a way around it - there is no
  web api to install one, and the private key would have to leave the page to do it.
* **Username and password**, which this demo uses. `/sample-updb` creates an identity with a UPDB
  authenticator attached directly and returns the credentials, so an appetizer can hand out a working identity
  on the spot with no identity provider to configure. That convenience is the whole reason it is the demo's
  choice.
* **OIDC, via an external JWT signer on the network** - a bearer token in a header, which a browser sends
  happily. A production deployment can authenticate this way, which leaves identity with an identity provider
  instead of having the application mint credentials of its own. The sdk supports it through
  `edge-apis.NewJwtCredentials`; it needs an `ext-jwt-signer` configured on the network and something to obtain
  the token, which is why this demo does not use it.

Two further adjustments in `clients/wasm/main.go` are what make the username/password path work in a browser:

* **Legacy authentication is pinned** (`pinLegacyAuth`). When a controller advertises OIDC the sdk switches to
  it, and that flow posts the credentials to the authorize endpoint and reads an auth request id back out of a
  response *header*. Script can only see headers a server lists in `Access-Control-Expose-Headers`, so unless
  the controller exposes `auth-request-id` it dead-ends with
  `could not find auth request id header from authorize endpoint`. Legacy authentication returns its token in
  the body, which is always readable. This is about the sdk performing that exchange on behalf of a
  username/password; it is not an argument against OIDC as a deployment choice.
* **The controller CA pool is supplied explicitly** (`controllerCaPool`, fetched from the controller's
  `/.well-known/est/cacerts`). A UPDB identity enrolls nothing, so it carries no ca bundle, and a wasm build
  has no system trust store to fall back on.

### How the edge router connection is trusted

Reaching a router is two layers: the browser opens a WebSocket to the router's `wss` address, and the sdk then
runs a *second*, ziti TLS handshake inside it. Two things about that inner handshake matter.

**The certificate on it is the router's publicly trusted one, not a ziti-signed one.** The ziti CA pool - the
right pool for the controller - is the wrong pool here, and using it fails with
`x509: certificate signed by unknown authority` followed by `no edge routers connected in time`. Public roots
are needed, and a wasm build has no system trust store, so `clients/wasm/main.go` imports
`golang.org/x/crypto/x509roots/fallback` for Mozilla's root list and points `RootCAs` at
`x509.SystemCertPool()`.

**The sdk chooses the identity for that handshake in `CtrlClient.GetIdentity`, which prefers credentials
implementing `edge-apis.IdentityProvider`.** That interface is the only hook for supplying the TLS config, so
`useBrowserTrustForRouters` swaps in credentials implementing it, wrapping an identity built from the **api
session certificate** the controller issues during authentication. That certificate is what identifies the
client to the router, standing in for the client certificate a browser cannot present - which is why the swap
happens after `Authenticate()`.

Edge routers are also filtered to `wss:` addresses via `Options.EdgeRouterUrlFilter`, so the sdk doesn't spend
time on `tls:` addresses a controller advertises alongside them and which a browser cannot use.

### What the network has to provide

A browser cannot open a raw TCP socket, so on `js/wasm` the sdk registers only the `wss` address parser. The
OpenZiti network therefore has to offer:

1. **At least one edge router advertising a `wss` address.** Routers offering only `tls:` are invisible to the
   browser client. A plain `ws` binding will not do either - the parser compiled into a `js/wasm` build is
   `wss` only.
2. **Browser-trusted certificates on the controller's edge client API and on that `wss` address**, plus CORS
   allowing the origin the page is served from. Authentication and the router WebSocket both go through the
   browser, which has no way to skip certificate verification.

The `ziti edge quickstart` used by `docker-compose.yml` satisfies neither: its PKI is self-signed and its
router has no `wss` binding. The command line clients are unaffected - they build a trust pool from the
enrollment token - so use those against a quickstart, and point the browser client at a network that meets the
two requirements above.

## Building and Publishing the Container

`publishContainer.sh` builds the Go binary, embeds the current git SHA into `http_content/version.html`,
and builds a multi-arch Docker image (`linux/amd64` and `linux/arm64`).

**Push to Docker Hub** (tags as `openziti/appetizer:latest`):
```bash
./publishContainer.sh
```

**Load locally** (for testing with Docker Compose before pushing):
```bash
./publishContainer.sh local
```

The script requires `docker buildx`. The image is published to `openziti/appetizer:latest` on Docker Hub.

## Using the Demo

Once the application is running, go to http://localhost:18000/. You'll see a small UI.
Enter your email or some unique id and click the button to "Add to OpenZiti". Read the instructions,
and click on the link to download token. After you have downloaded token you should be able to `go run` the
examples as shown on the second page.
