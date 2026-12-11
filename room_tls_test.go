package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestTunnelAndIPv6ServeTheSameCertificate(t *testing.T) {
	dir := t.TempDir()
	config := directConfig{roomURL: "https://room.example.test:35616", url: "https://[::1]:9443"}
	room, _, identity, err := config.endpoints(nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	leaf := identity.Certificates[0].Certificate[0]
	trusted, err := x509.ParseCertificate(leaf)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(trusted)

	entry, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer entry.Close()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			w.Header().Set("X-Room-Transport", "https")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	go serveRoomTLS(entry, handler, room, identity)
	movie, err := listenDirect("https://[::1]:0", identity)
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	defer movie.Close()
	movieServer := &http.Server{Handler: handler}
	defer movieServer.Close()
	go movieServer.Serve(movie)

	for _, endpoint := range []struct{ name, addr string }{
		{room.Hostname(), entry.Addr().String()}, {"::1", movie.Addr().String()},
	} {
		transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: endpoint.name}}
		client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
		resp, err := client.Get("https://" + endpoint.addr + "/")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		transport.CloseIdleConnections()
		if resp.StatusCode != 204 || resp.Header.Get("X-Room-Transport") != "https" || !bytes.Equal(resp.TLS.PeerCertificates[0].Raw, leaf) {
			t.Fatalf("%s did not serve the shared TLS identity", endpoint.addr)
		}
	}
	client := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("GET", "http://"+entry.Addr().String()+"/test?q=a", nil)
	for _, host := range []string{"localhost", room.Host} {
		req.Host = host
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if host == "localhost" && resp.StatusCode != 204 {
			t.Fatal("local HTTP unavailable")
		}
		if host == room.Host && (resp.StatusCode != 307 || resp.Header.Get("Location") != room.String()+"/test?q=a") {
			t.Fatal("incorrect HTTPS redirect")
		}
	}
	_, _, second, err := config.endpoints(nil, dir)
	if err != nil || !bytes.Equal(second.Certificates[0].Certificate[0], leaf) {
		t.Fatal("identity changed on restart")
	}
}
