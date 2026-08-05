//go:build js && wasm

// This is the browser flavor of the appetizer clients. It compiles the OpenZiti
// golang sdk to WebAssembly and exposes a tiny promise-based API to JavaScript so
// a plain web page can talk to the reflect service without any tunneler, agent or
// browser extension involved.
//
// It authenticates with a username and password because an appetizer can mint
// those on demand with no identity provider to configure. A production browser
// client could instead authenticate with OIDC, via an external JWT signer on the
// network, which the sdk supports through JWT credentials.
//
// What is not an option either way is a certificate identity: OpenZiti certificate
// authentication is mutual TLS, and no JavaScript api can attach a client
// certificate to a request.
//
// Build it with:
//
//	./buildWasm.sh
//
// which is the equivalent of:
//
//	GOOS=js GOARCH=wasm go build -o http_content/wasm/appetizer.wasm ./clients/wasm
package main

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall/js"

	"github.com/openziti/identity"
	edge_apis "github.com/openziti/sdk-golang/edge-apis"
	"github.com/openziti/sdk-golang/ziti"
	"github.com/openziti/sdk-golang/ziti/edge"
	"github.com/openziti/sdk-golang/ziti/enroll"
	"github.com/sirupsen/logrus"

	// supplies Mozilla's root certificates. A wasm build has no system trust
	// store, and the sdk needs one to verify edge router certificates on its own
	// TLS handshake inside the browser's WebSocket.
	_ "golang.org/x/crypto/x509roots/fallback"
)

// app holds the ziti context and reflect connection for the page. A browser tab
// only ever needs one of each, so the JS side never has to juggle handles.
type app struct {
	mu      sync.Mutex
	zitiCtx ziti.Context
	conn    edge.Conn
	writer  *bufio.Writer
	svcName string
	// generation bumps on every dial so a reader goroutine left over from a
	// previous connection stays quiet instead of emitting to the page
	generation int

	handlerMu sync.Mutex
	handlers  js.Value
}

var a = &app{handlers: js.Null()}

func main() {
	logrus.SetLevel(logrus.InfoLevel)
	logrus.SetOutput(io.MultiWriter(os.Stderr, logEmitter{}))

	ziti := js.ValueOf(map[string]any{})
	ziti.Set("setHandlers", asyncFunc(false, func(args []js.Value) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("setHandlers requires an object of callbacks")
		}
		a.setHandlers(args[0])
		return nil, nil
	}))
	ziti.Set("connectWithPassword", asyncFunc(true, func(args []js.Value) (any, error) {
		if len(args) < 3 {
			return nil, fmt.Errorf("connectWithPassword requires a username, a password and a service name")
		}
		return a.connectWithPassword(args[0].String(), args[1].String(), args[2].String(), optionalArg(args, 3))
	}))
	ziti.Set("services", asyncFunc(true, func(args []js.Value) (any, error) {
		return a.services()
	}))
	ziti.Set("send", asyncFunc(true, func(args []js.Value) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("send requires a message")
		}
		return nil, a.send(args[0].String())
	}))
	ziti.Set("disconnect", asyncFunc(true, func(args []js.Value) (any, error) {
		a.disconnect()
		return nil, nil
	}))

	js.Global().Set("zitiWasm", ziti)

	// let the page know the wasm module finished loading and is usable
	a.emit("onReady")
	logrus.Info("openziti wasm client loaded")

	// wasm programs must not return from main or the runtime shuts down and
	// every function handed to JavaScript stops working
	<-make(chan struct{})
}

// connectWithPassword authenticates with a username and password, as issued by the
// appetizer's /sample-updb. Any credential that travels in the request works from a
// browser - a bearer token from an external JWT signer would too; a client
// certificate would not.
func (a *app) connectWithPassword(username, password, serviceName, controllerUrl string) (any, error) {
	if strings.TrimSpace(controllerUrl) == "" {
		return nil, fmt.Errorf("a controller url is required to authenticate with a username and password")
	}

	cfg := &ziti.Config{ZtAPI: clientApiUrl(controllerUrl)}
	credentials := edge_apis.NewUpdbCredentials(username, password)

	// a username/password identity enrolls nothing, so it carries no ca bundle of
	// its own; both the controller connection and the router handshake need one
	// supplied here
	cas, err := controllerCas(cfg.ZtAPI)
	if err != nil {
		return nil, err
	}
	credentials.CaPool = poolOf(cas)
	cfg.Credentials = credentials

	return a.dial(cfg, serviceName, cas)
}

// controllerCas fetches the controller's ca bundle over the browser's own verified
// connection.
func controllerCas(clientApi string) ([]*x509.Certificate, error) {
	cas := enroll.FetchCertificates(clientApi, x509.NewCertPool())
	if len(cas) == 0 {
		return nil, fmt.Errorf("could not fetch the ca bundle from %s - check that it is reachable from this "+
			"browser, presents a certificate it trusts and allows cross origin requests", clientApi)
	}
	logrus.Infof("trusting %d ca certificate(s) from the controller", len(cas))
	return cas, nil
}

func poolOf(certs []*x509.Certificate) *x509.CertPool {
	pool := x509.NewCertPool()
	for _, cert := range certs {
		pool.AddCert(cert)
	}
	return pool
}

// routerTrustPool is what the sdk verifies an edge router against on its own TLS
// handshake inside the browser's WebSocket.
//
// It holds both public roots and the controller's ca bundle, because either can be
// what a router presents there. A router fronted by a publicly trusted certificate
// needs the public roots, which a wasm build only has because of the
// x509roots/fallback import - x509.SystemCertPool is otherwise empty here. A router
// presenting its ziti certificate, as a self-contained network's will, needs the
// controller's bundle. Trusting both means neither topology needs configuring.
func routerTrustPool(controllerCas []*x509.Certificate) *x509.CertPool {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		logrus.Warn("no public root certificates available, trusting only the controller's ca bundle")
		pool = x509.NewCertPool()
	}
	for _, cert := range controllerCas {
		pool.AddCert(cert)
	}
	return pool
}

// dial authenticates the config against the controller and connects to a service.
func (a *app) dial(cfg *ziti.Config, serviceName string, controllerCas []*x509.Certificate) (any, error) {
	// a browser can only reach routers over wss, so don't let the sdk waste time
	// on the tls addresses the controller also advertises
	options := *ziti.DefaultOptions
	options.EdgeRouterUrlFilter = func(addr string) bool {
		return strings.HasPrefix(addr, "wss:")
	}

	zitiCtx, err := ziti.NewContextWithOpts(cfg, &options)
	if err != nil {
		return nil, fmt.Errorf("could not create a ziti context: %w", err)
	}

	pinLegacyAuth(zitiCtx)

	if err := zitiCtx.Authenticate(); err != nil {
		zitiCtx.Close()
		return nil, fmt.Errorf("could not authenticate with the controller at %s: %w", cfg.ZtAPI, err)
	}

	useBrowserTrustForRouters(zitiCtx, cfg.Credentials, routerTrustPool(controllerCas))

	identityName := ""
	if detail, idErr := zitiCtx.GetCurrentIdentity(); idErr == nil && detail != nil && detail.Name != nil {
		identityName = *detail.Name
	}

	conn, err := zitiCtx.Dial(serviceName)
	if err != nil {
		zitiCtx.Close()
		return nil, fmt.Errorf("could not dial service %s: %w", serviceName, err)
	}
	logrus.Infof("end to end encrypted connection to %s established", serviceName)

	a.replaceConn(zitiCtx, conn, serviceName)

	return map[string]any{
		"identity":   identityName,
		"service":    serviceName,
		"controller": fmt.Sprint(cfg.ZtAPI),
	}, nil
}

// browserIdentity overrides the root pool used for the sdk's own TLS handshake to
// an edge router. Connecting to a router is two layers: the browser opens a
// WebSocket to the router's wss address, then the sdk runs a second ziti TLS
// handshake inside it, and that second one is what this pool is for.
type browserIdentity struct {
	identity.Identity
	roots *x509.CertPool
}

func (b *browserIdentity) ClientTLSConfig() *tls.Config {
	cfg := b.Identity.ClientTLSConfig()
	if cfg == nil {
		cfg = &tls.Config{}
	}
	cfg.RootCAs = b.roots
	return cfg
}

// identityProviderCredentials makes credentials satisfy edge-apis.IdentityProvider.
// CtrlClient.GetIdentity prefers that interface over building an identity itself,
// which is the only hook for controlling the TLS config used to reach routers.
type identityProviderCredentials struct {
	edge_apis.Credentials
	id identity.Identity
}

func (c *identityProviderCredentials) GetIdentity() identity.Identity {
	return c.id
}

// useBrowserTrustForRouters must be called after Authenticate, because it builds
// on the api session certificate the controller issues during authentication.
// That certificate is what identifies this client to the router on the inner
// handshake - it stands in for the client certificate a browser cannot present.
func useBrowserTrustForRouters(zitiCtx ziti.Context, credentials edge_apis.Credentials, roots *x509.CertPool) {
	impl, ok := zitiCtx.(*ziti.ContextImpl)
	if !ok || impl.CtrlClt == nil {
		logrus.Warn("could not reach the controller client to set up router trust")
		return
	}
	if impl.CtrlClt.ApiSessionCertificate == nil {
		logrus.Warn("no api session certificate was issued, router connections will likely fail")
		return
	}

	sdkIdentity := identity.NewClientTokenIdentityWithPool(
		[]*x509.Certificate{impl.CtrlClt.ApiSessionCertificate},
		impl.CtrlClt.ApiSessionPrivateKey,
		nil,
	)

	impl.CtrlClt.Credentials = &identityProviderCredentials{
		Credentials: credentials,
		id:          &browserIdentity{Identity: sdkIdentity, roots: roots},
	}
	logrus.Info("edge router connections will verify against public roots and the controller's ca bundle")
}

// pinLegacyAuth keeps the sdk on the legacy authentication endpoints instead of
// letting it switch to OIDC when the controller advertises support.
//
// The OIDC flow reads the auth request id out of a response header on the
// authorize endpoint. Browsers only let script see response headers a server
// explicitly lists in Access-Control-Expose-Headers, so unless the controller
// exposes 'auth-request-id' that flow dead-ends in a browser with:
//
//	failed to initiate authorization flow: could not find auth request id header
//
// Legacy authentication returns its token in the response body, which is always
// readable.
func pinLegacyAuth(zitiCtx ziti.Context) {
	impl, ok := zitiCtx.(*ziti.ContextImpl)
	if !ok || impl.CtrlClt == nil {
		logrus.Warn("could not pin the sdk to legacy authentication")
		return
	}
	impl.CtrlClt.SetAllowOidcDynamicallyEnabled(false)
	impl.CtrlClt.SetUseOidc(false)
}

// services lists the services the connected identity is allowed to use. It is
// not needed to send messages, it just makes for a more interesting demo page.
func (a *app) services() (any, error) {
	a.mu.Lock()
	zitiCtx := a.zitiCtx
	a.mu.Unlock()

	if zitiCtx == nil {
		return nil, fmt.Errorf("not connected")
	}
	found, err := zitiCtx.GetServices()
	if err != nil {
		return nil, fmt.Errorf("could not list services: %w", err)
	}
	names := make([]any, 0, len(found))
	for _, svc := range found {
		if svc.Name != nil {
			names = append(names, *svc.Name)
		}
	}
	return names, nil
}

// send writes one newline delimited message to the reflect service. The server
// hangs up on idle connections, so a failed write triggers one redial attempt
// before giving up - the same thing clients/reflect.go does at the terminal.
func (a *app) send(message string) error {
	message = strings.TrimRight(message, "\r\n")
	if strings.TrimSpace(message) == "" {
		return fmt.Errorf("nothing to send")
	}

	a.mu.Lock()
	writer := a.writer
	zitiCtx := a.zitiCtx
	svcName := a.svcName
	a.mu.Unlock()

	if writer == nil || zitiCtx == nil {
		return fmt.Errorf("not connected")
	}

	if err := writeLine(writer, message); err == nil {
		return nil
	}
	logrus.Info("connection appears to be closed, redialing...")

	conn, err := zitiCtx.Dial(svcName)
	if err != nil {
		return fmt.Errorf("connection was closed and could not be re-established: %w", err)
	}
	a.replaceConn(zitiCtx, conn, svcName)

	a.mu.Lock()
	writer = a.writer
	a.mu.Unlock()

	if err := writeLine(writer, message); err != nil {
		return fmt.Errorf("could not send the message: %w", err)
	}
	return nil
}

func writeLine(writer *bufio.Writer, message string) error {
	if _, err := writer.WriteString(message + "\n"); err != nil {
		return err
	}
	return writer.Flush()
}

func (a *app) disconnect() {
	a.mu.Lock()
	conn, zitiCtx := a.conn, a.zitiCtx
	a.conn, a.zitiCtx, a.writer, a.svcName = nil, nil, nil, ""
	a.generation++
	a.mu.Unlock()

	if conn != nil {
		_ = conn.Close()
	}
	if zitiCtx != nil {
		zitiCtx.Close()
	}
	logrus.Info("disconnected")
}

// replaceConn swaps in a freshly dialed connection and starts reading from it.
func (a *app) replaceConn(zitiCtx ziti.Context, conn edge.Conn, svcName string) {
	a.mu.Lock()
	old := a.conn
	a.generation++
	generation := a.generation
	a.zitiCtx = zitiCtx
	a.conn = conn
	a.writer = bufio.NewWriter(conn)
	a.svcName = svcName
	a.mu.Unlock()

	if old != nil && old != conn {
		_ = old.Close()
	}
	go a.read(conn, generation)
}

// read pumps whatever the reflect server sends back to the page. The server
// replies with one line per message received.
func (a *app) read(conn edge.Conn, generation int) {
	reader := bufio.NewReader(conn)
	for {
		line, err := reader.ReadString('\n')
		if a.stale(generation) {
			return
		}
		if err != nil {
			if line = strings.TrimSpace(line); line != "" {
				a.emit("onMessage", line)
			}
			a.emit("onClose", err.Error())
			return
		}
		if line = strings.TrimSpace(line); line != "" {
			a.emit("onMessage", line)
		}
	}
}

func (a *app) stale(generation int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.generation != generation
}

func (a *app) setHandlers(handlers js.Value) {
	a.handlerMu.Lock()
	a.handlers = handlers
	a.handlerMu.Unlock()
}

// emit calls one of the callbacks the page registered with setHandlers. Missing
// callbacks are simply ignored so a page can subscribe to only what it cares about.
func (a *app) emit(name string, args ...any) {
	a.handlerMu.Lock()
	handlers := a.handlers
	a.handlerMu.Unlock()

	if handlers.IsNull() || handlers.IsUndefined() {
		return
	}
	fn := handlers.Get(name)
	if fn.Type() != js.TypeFunction {
		return
	}
	fn.Invoke(args...)
}

// logEmitter forwards sdk logging to the page so the demo can show what the sdk
// is up to without making people open devtools.
type logEmitter struct{}

func (logEmitter) Write(p []byte) (int, error) {
	a.emit("onLog", strings.TrimSpace(string(p)))
	return len(p), nil
}

// asyncFunc wraps a go function as a JavaScript function. When async is true the
// work runs on a goroutine and a Promise is returned - necessary for anything
// that talks to the network, because blocking the single wasm thread would
// deadlock the browser. Synchronous wrappers are used for trivial calls only.
func asyncFunc(async bool, fn func(args []js.Value) (any, error)) js.Func {
	return js.FuncOf(func(_ js.Value, args []js.Value) any {
		if !async {
			result, err := fn(args)
			if err != nil {
				panic(jsError(err))
			}
			return js.ValueOf(result)
		}

		executor := js.FuncOf(func(_ js.Value, promiseArgs []js.Value) any {
			resolve, reject := promiseArgs[0], promiseArgs[1]
			go func() {
				defer func() {
					if r := recover(); r != nil {
						reject.Invoke(jsError(fmt.Errorf("unexpected failure: %v", r)))
					}
				}()
				result, err := fn(args)
				if err != nil {
					reject.Invoke(jsError(err))
					return
				}
				resolve.Invoke(js.ValueOf(result))
			}()
			return nil
		})
		// the executor is invoked synchronously by the Promise constructor, so it
		// is safe to release it as soon as the promise exists
		defer executor.Release()
		return js.Global().Get("Promise").New(executor)
	})
}

func jsError(err error) js.Value {
	return js.Global().Get("Error").New(err.Error())
}

// optionalArg reads an argument that JavaScript is allowed to leave off entirely.
func optionalArg(args []js.Value, index int) string {
	if len(args) <= index {
		return ""
	}
	if arg := args[index]; arg.Type() == js.TypeString {
		return arg.String()
	}
	return ""
}

// clientApiUrl appends the edge client api path unless it is already there.
func clientApiUrl(controllerUrl string) string {
	controllerUrl = strings.TrimSuffix(controllerUrl, "/")
	if strings.Contains(controllerUrl, "/edge/client/v1") {
		return controllerUrl
	}
	return edge_apis.ClientUrl(controllerUrl)
}
