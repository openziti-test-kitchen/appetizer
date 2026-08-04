// devserver serves the browser client from the local working tree while borrowing
// the identities and service naming of an appetizer running somewhere else. That
// means the page and the wasm module can be iterated on without a local OpenZiti
// network.
//
// The page fetches /sample-updb and /meta as relative urls and an appetizer sends
// no CORS headers, so those two endpoints are proxied rather than linked. The
// upstream instance has to be new enough to serve /sample-updb.
//
//	./buildWasm.sh
//	go run ./clients/wasm/devserver
//	open http://localhost:18001/wasm/
//
// Set OPENZITI_APPETIZER_URL to borrow from a different appetizer instance and
// OPENZITI_DEVSERVER_PORT to listen somewhere other than 18001.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"openziti-test-kitchen/appetizer/static"
	"os"
	"time"

	"github.com/sirupsen/logrus"
)

const defaultAppetizerUrl = "https://appetizer.openziti.io"
const defaultPort = "18001"

func main() {
	upstream := os.Getenv("OPENZITI_APPETIZER_URL")
	if upstream == "" {
		upstream = defaultAppetizerUrl
	}
	port := os.Getenv("OPENZITI_DEVSERVER_PORT")
	if port == "" {
		port = defaultPort
	}

	if _, err := os.Stat("http_content/wasm/appetizer.wasm"); err != nil {
		logrus.Fatal("http_content/wasm/appetizer.wasm is missing. run ./buildWasm.sh first")
	}

	mux := http.NewServeMux()
	mux.Handle("/sample-updb", proxy(upstream))
	mux.Handle("/meta", meta(upstream))
	mux.Handle("/", static.Precompressed(http.Dir("http_content")))

	logrus.Infof("borrowing identities and service names from %s", upstream)
	if browserCtrl := os.Getenv("OPENZITI_BROWSER_CTRL"); browserCtrl != "" {
		logrus.Infof("telling the browser client to use the controller at %s", browserCtrl)
	} else {
		logrus.Infof("no OPENZITI_BROWSER_CTRL set, using whichever controller %s advertises", upstream)
	}
	logrus.Infof("browser client available at http://localhost:%s/wasm/", port)

	svr := &http.Server{Addr: ":" + port, Handler: mux}
	if err := svr.ListenAndServe(); err != nil {
		logrus.Fatal(err)
	}
}

// meta proxies the upstream appetizer's metadata but overlays the browser
// reachable controller url from the local environment, since the upstream
// instance doesn't necessarily publish one.
func meta(upstream string) http.Handler {
	client := &http.Client{Timeout: 30 * time.Second}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		metadata := map[string]string{}

		resp, err := client.Get(upstream + "/meta")
		if err != nil {
			logrus.Warnf("could not read metadata from %s, using defaults: %v", upstream, err)
		} else {
			defer func() { _ = resp.Body.Close() }()
			if err := json.NewDecoder(resp.Body).Decode(&metadata); err != nil {
				logrus.Warnf("could not parse metadata from %s, using defaults: %v", upstream, err)
			}
		}

		if browserCtrl := os.Getenv("OPENZITI_BROWSER_CTRL"); browserCtrl != "" {
			metadata["browserController"] = browserCtrl
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(metadata)
	})
}

// proxy forwards a GET to the upstream appetizer and copies the response back.
// Only the two endpoints the browser client needs are proxied, and both are plain
// GETs, so there's no need for anything more elaborate.
func proxy(upstream string) http.Handler {
	client := &http.Client{Timeout: 30 * time.Second}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		url := upstream + r.URL.Path
		if r.URL.RawQuery != "" {
			url += "?" + r.URL.RawQuery
		}

		resp, err := client.Get(url)
		if err != nil {
			logrus.Warnf("could not reach %s: %v", url, err)
			http.Error(w, fmt.Sprintf("could not reach the appetizer at %s", upstream), http.StatusBadGateway)
			return
		}
		defer func() { _ = resp.Body.Close() }()

		if contentType := resp.Header.Get("Content-Type"); contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		w.WriteHeader(resp.StatusCode)
		if _, err := io.Copy(w, resp.Body); err != nil {
			logrus.Warnf("could not relay the response from %s: %v", url, err)
			return
		}
		logrus.Infof("proxied %s -> %s (HTTP %d)", r.URL.Path, url, resp.StatusCode)
	})
}
