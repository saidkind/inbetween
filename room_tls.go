package main

import (
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/soheilhy/cmux"
)

// Accept a TLS ClientHello on the existing FRP target port while preserving
// local HTTP clients. TLS wraps the matched connection so net/http sets r.TLS.
func serveRoomTLS(listener net.Listener, handler http.Handler, room *url.URL, identity *tls.Config) error {
	mux := cmux.New(listener)
	mux.SetReadTimeout(10 * time.Second)
	encrypted := mux.Match(cmux.TLS())
	plain := mux.Match(cmux.Any())
	httpService := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Host, room.Host) {
			http.Redirect(w, r, room.String()+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		handler.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 10 * time.Second}
	httpsService := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, TLSConfig: identity.Clone()}
	defer httpService.Close()
	defer httpsService.Close()
	defer mux.Close()
	results := make(chan error, 3)
	go func() { results <- httpService.Serve(plain) }()
	go func() { results <- httpsService.ServeTLS(encrypted, "", "") }()
	go func() { results <- mux.Serve() }()
	return <-results
}
