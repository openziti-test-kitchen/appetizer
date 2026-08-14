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
| `OPENZITI_CTRL_PUBLIC` | no | `OPENZITI_CTRL` | Controller URL for the browser client, published to the page by `/meta`. Set it only when browsers reach the client API at a different hostname than sdk clients. See [The Browser (WASM) Client](#the-browser-wasm-client). |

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

`docker-compose.yml` brings up a local stack:

| Service | What it is |
|---|---|
| `init-ziti-dir` | runs once, hands `./.ziti` to the uid the ziti image runs as, then exits |
| `quickstart` | a ziti controller, run with `--no-router` so the router below can be configured for browsers |
| `router` | an edge router serving both a `tls` listener for the command line clients and a `wss` listener for the browser client, on one port |
| `appetizer` | this project, namespaced as `local`, at http://localhost:18000 |

```bash
docker compose up
```

That is the whole setup. No directories to create, no permissions to fix.

The controller's PKI, database and the router's identity are written to `./.ziti`, which is gitignored. To start the
network over, delete that directory and bring the stack back up:

```bash
docker compose down
sudo rm -rf .ziti      # sudo because the files inside belong to the ziti container's uid
docker compose up
```

`init-ziti-dir` exists because `./.ziti` is a bind mount: docker creates it root owned when it is missing, and the ziti
image runs as uid 2171, so the controller would fail on `mkdir /ziti/pki: permission denied`. The init service chowns the
directory before anything else starts.

### Addressing

The controller and router advertise themselves as `quickstart.127.0.0.1.nip.io` and
`router.127.0.0.1.nip.io`. nip.io resolves any `*.127.0.0.1.nip.io` name to `127.0.0.1`, so everything on the
host - the command line clients and the browser alike - reaches them through the published ports with no
`/etc/hosts` entry. Inside the compose network, network aliases on both services point the same two names at
the containers instead, so the services reach each other by the same addresses they advertise.

Clients are told where to connect by the network rather than by configuration, so an advertised name has to
resolve both inside the compose network and on the host. The aliases are what let one name do both.

With the stack up, run a command line client against the `local`-namespaced services:

```bash
go run clients/reflect.go local_reflectService <your-jwt-file>
```

If your DNS refuses to return `127.0.0.1` for an external name - some resolvers strip such answers as DNS rebinding protection - nip.io will not resolve, and hosts file entries for the two names are the fallback:

```
127.0.0.1 quickstart.127.0.0.1.nip.io router.127.0.0.1.nip.io
```

### Also running the browser client locally

The browser client needs two more things, because everything it talks to is reached through the browser rather than through the sdk.

**Trust the stack's CA.** The controller and the router both present certificates from the ziti CA that `docker compose up` generates in `./.ziti`. Install its root into your trust store once:

```
.ziti/pki/root-ca/certs/root-ca.cert
```

On macOS, open it in Keychain Access and mark it trusted for SSL; on Linux, add it to the system store your browser reads; on Windows, import it under Trusted Root Certification Authorities. Deleting `./.ziti` regenerates the CA, so the installed root has to be replaced along with it.

Nothing else needs configuring. Both the controller and the router are reachable from the browser at their nip.io names, and the controller already sends permissive CORS headers, so `OPENZITI_CTRL_PUBLIC` can stay unset - the page is given `OPENZITI_CTRL`, which here is an address the browser can use.

**Use an appetizer image that has the browser client.

```bash
docker compose up
```

Then open http://localhost:18000/wasm/. 

## The Browser (WASM) Client

Alongside the command line clients there's a second implementation of the reflect client: a web app that runs the OpenZiti golang sdk compiled to WebAssembly. It gets a throwaway identity, dials the reflect service and exchanges messages entirely from the page. No tunneler, no agent, no browser extension.

* `clients/wasm/main.go` - the go program. It publishes a promise-based API on `globalThis.zitiWasm`:
  `setHandlers`, `connectWithPassword`, `send`, `services`, `disconnect`.
* `http_content/wasm/` - the page that drives it (`index.html`, `app.js`, `wasm.css`).

### Building it

```bash
./buildWasm.sh
```

That compiles `./clients/wasm` for `js/wasm` into `http_content/wasm/appetizer.wasm`, writes a gzipped copy next to it, and copies `wasm_exec.js` out of your `GOROOT`. All three are build artifacts and are gitignored.
`publishContainer.sh` runs it before building the image.

The binary is around 50mb uncompressed and 8mb gzipped, so the static file handler in `static/` serves the `.gz` copy to any browser that accepts gzip. Build before starting the server, or the page will report that it could not load `appetizer.wasm`.

Once built, the app is at http://localhost:18000/wasm/ and is linked from the landing page.

### Pointing it at a controller

The page is told which controller to use by `/meta`, because it cannot work it out for itself: a
username/password credential carries no controller address, unlike an enrolled identity, whose `ztAPI` field would have named one.

By default that is `OPENZITI_CTRL`, the controller the appetizer already manages, which is the right answer whenever the same hostname also serves browsers - it needs a publicly trusted certificate and permissive CORS to do so.

Set `OPENZITI_CTRL_PUBLIC` when browsers reach the client API somewhere other than `OPENZITI_CTRL` - for instance where a publicly trusted hostname is placed in front of the client API and the sdk-facing hostname presents a ziti-signed certificate a browser will reject. That address cannot be discovered: a controller advertises only the sdk-facing hostname in its `/version` response, even when reached through another one, so it has to be configured. The page also accepts `?ctrl=<url>` to try one without a redeploy.

### Working on the page

The appetizer serves `http_content` straight from the working tree, so `go run ./main.go` is the whole loop:
edit `app.js` or run `./buildWasm.sh`, then reload. Responses carry `Cache-Control: no-cache`, so a rebuilt wasm binary is picked up rather than served from cache.

To work on the page without running an appetizer of your own - no controller credentials, no network to bootstrap - serve `http_content` with any static file server and name an appetizer instance with `?appetizer=`:

```bash
./buildWasm.sh
cd http_content && python3 -m http.server 18001
open 'http://localhost:18001/wasm/?appetizer=https://appetizer.openziti.io'
```

The page then reads `/meta` and `/sample-updb` from that instance cross-origin, which the appetizer allows - both are unauthenticated and return nothing specific to the caller, so a permissive origin exposes nothing a direct request would not. Note that a plain static server sends the uncompressed 50mb wasm rather than the gzipped copy.

### Choosing a credential

A browser can use any credential that travels in the request itself, and none that has to be presented during the TLS handshake:

* **Certificate identities do not work from a page.** OpenZiti certificate authentication is **mutual TLS**, and no JavaScript api can attach a client certificate to a request, so authentication fails with `INVALID_AUTH`. Installing the certificate in the browser's own store is not a way around it - there is no web api to install one, and the private key would have to leave the page to do it.
* **Username and password**, which this demo uses. `/sample-updb` creates an identity with a UPDB
  authenticator attached directly and returns the credentials, so an appetizer can hand out a working identity on the spot with no identity provider to configure. `?name=<name>` asks for a particular identity name, which also becomes the username; without it a random one is generated. The browser client passes the name the landing page's "Try it in your Browser" button carries in its own `?name=`. Names may contain letters, digits and `. _ @ + -`, and have to be 4-100 characters once the instance prefix is added, because that is what a controller allows for a username. Requesting a name that already exists replaces that identity, the same way `/add-me-to-openziti` does.
* **OIDC, via an external JWT signer on the network** - a bearer token in a header, which a browser sends happily. A production deployment can authenticate this way, which leaves identity with an identity provider instead of having the application mint credentials of its own. The sdk supports it through `edge-apis.NewJwtCredentials`; it needs an `ext-jwt-signer` configured on the network and something to obtain the token, which is why this demo does not use it.

Two adjustments in `clients/wasm/main.go` make the username/password path work in a browser:

* **Legacy authentication is pinned** (`pinLegacyAuth`). When a controller advertises OIDC the sdk switches to it, and that flow posts the credentials to the authorize endpoint and reads an auth request id back out of a response *header*. Script can only see headers a server lists in `Access-Control-Expose-Headers`, so unless the controller exposes `auth-request-id` it dead-ends with `could not find auth request id header from authorize endpoint`. Legacy authentication returns its token in the body, which is always readable.
* **The controller CA pool is supplied explicitly** (`controllerCaPool`, fetched from the controller's `/.well-known/est/cacerts`). A UPDB identity enrolls nothing, so it carries no ca bundle, and a wasm build has no system trust store to fall back on.

### How the edge router connection is trusted

Reaching a router is two layers: the browser opens a WebSocket to the router's `wss` address, and the sdk then runs a *second*, ziti TLS handshake inside it. Two things about that inner handshake matter.

**Its root pool is not the controller's.** The certificate a router presents there may be ziti-signed, as in a self-contained network, or publicly trusted, where the `wss` address is fronted with one. `routerTrustPool` trusts both: Mozilla's root list, which a wasm build only has because of the
`golang.org/x/crypto/x509roots/fallback` import - `x509.SystemCertPool` is empty here otherwise - together with the controller's ca bundle. Supplying the wrong one fails with `x509: certificate signed by unknown authority` followed by `no edge routers connected in time`.

**The sdk chooses the identity for that handshake in `CtrlClient.GetIdentity`, which prefers credentials implementing `edge-apis.IdentityProvider`.** That interface is the only hook for supplying the TLS config, so `useBrowserTrustForRouters` swaps in credentials implementing it, wrapping an identity built from the **api session certificate** the controller issues during authentication. That certificate is what identifies the client to the router, standing in for the client certificate a browser cannot present - which is why the swap happens after `Authenticate()`.

Edge routers are also filtered to `wss:` addresses via `Options.EdgeRouterUrlFilter`, so the sdk doesn't spend time on `tls:` addresses a controller advertises alongside them and which a browser cannot use.

### What the network has to provide

A browser cannot open a raw TCP socket, so on `js/wasm` the sdk registers only the `wss` address parser. The OpenZiti network therefore has to offer:

1. **At least one edge router advertising a `wss` address.** Routers offering only `tls:` are invisible to the browser client. A plain `ws` binding will not do either - the parser compiled into a `js/wasm` build is `wss` only. The `wss` listener can share a port with the `tls` one, as it does in `docker/router.yaml`: the TLS listener underneath is shared per bind address and selects a config per connection from the ALPN protocols in the ClientHello, where sdk clients ask for `ziti-edge` and browsers ask for `http/1.1` or `h2`.
2. **Browser-trusted certificates on the controller's edge client API and on that `wss` address**, plus CORS allowing the origin the page is served from. Authentication and the router WebSocket both go through the browser, which has no way to skip certificate verification.
3. **A `wss` listener that does not demand a client certificate.** A router wraps its identity so that every TLS handshake requires a peer certificate, which a browser cannot present. The handshake is rejected with
   `no client certificate presented` in the router log, while the page only reports
   `no edge routers connected in time`. Giving the `wss` transport its own identity avoids the wrapper:

   ```yaml
   transport:
     wss:
       identity:
         server_cert: "/ziti/router/router.server.chain.cert"
         server_key:  "/ziti/router/router.key"
         ca:          "/ziti/router/router.cas"
   ```

   Those can be the router's own enrolled certificates, as they are here, or a separate publicly trusted certificate if the `wss` address is fronted with one. Because these files are created *by* enrollment, `docker/router-bootstrap.sh` enrolls with a copy of the config truncated before this section - which is why it is last in the file.

"Browser-trusted" does not have to mean publicly trusted. The docker compose stack meets all three
requirements with the ziti CA it generates for itself, and a browser accepts the certificates on both the controller and the router once that CA is installed locally. See [Also running the browser client locally](#also-running-the-browser-client-locally).

Reaching a `wss` router from a **host** Go build rather than a browser takes two extra steps. The listener dispatches on ALPN, offering `h2` and `http/1.1`, which browsers negotiate automatically and host builds do not send by default - without it the router logs `not handler for requested protocols []` and the client sees a bare TLS error. A host build also registers only the `tls` address parser, so it needs `transport.AddAddressParser(wss.AddressParser{})`.

## Building and Publishing the Container

`publishContainer.sh` builds the browser client, embeds the current git SHA into `http_content/version.html`, and builds a multi-arch Docker image (`linux/amd64` and `linux/arm64`). The Go binary is compiled inside the image build so that buildx cross compiles it for each platform.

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
