package static

import (
	"mime"
	"net/http"
	"path"
	"strings"
)

// Precompressed wraps a static file server so that a request for a file which has
// a sibling .gz on disk is answered with the compressed copy whenever the browser
// accepts gzip. The wasm client is ~50mb raw and ~9mb gzipped, which is the
// difference between the browser app being usable and not.
func Precompressed(root http.Dir) http.Handler {
	fileServer := http.FileServer(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// the wasm binary and the page that drives it are rebuilt often, so
		// browsers must not serve a stale copy from cache. no-cache still allows a
		// conditional request, so an unchanged file costs a 304 rather than another
		// download.
		w.Header().Set("Cache-Control", "no-cache")

		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			fileServer.ServeHTTP(w, r)
			return
		}

		name := path.Clean(r.URL.Path)
		f, err := root.Open(name + ".gz")
		if err != nil {
			fileServer.ServeHTTP(w, r)
			return
		}
		defer func() { _ = f.Close() }()

		info, err := f.Stat()
		if err != nil || info.IsDir() {
			fileServer.ServeHTTP(w, r)
			return
		}

		contentType := mime.TypeByExtension(path.Ext(name))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Vary", "Accept-Encoding")
		http.ServeContent(w, r, name+".gz", info.ModTime(), f)
	})
}
