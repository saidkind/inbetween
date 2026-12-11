package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"inbetween/internal/auth"
	"inbetween/internal/server"
)

// One identity terminates TLS for both listeners. The tunnel may use IPv4 even
// when there is no IPv6 address to advertise for the separate media listener.
func (c directConfig) endpoints(accounts *auth.Service, dir string) (*url.URL, *server.DirectMedia, *tls.Config, error) {
	var room *url.URL
	var media *server.DirectMedia
	var hosts []string
	var err error
	if c.roomURL != "" {
		room, err = server.HTTPSOrigin(c.roomURL)
		if err != nil {
			return nil, nil, nil, err
		}
		hosts = append(hosts, room.Hostname())
	}
	if c.url != "" {
		media, err = server.NewDirectMedia(accounts, dir, c.url)
		if err != nil {
			return nil, nil, nil, err
		}
		u, _ := url.Parse(media.Origin)
		hosts = append(hosts, u.Hostname())
	}
	if len(hosts) == 0 {
		return nil, nil, nil, errors.New("请为证书指定 -room-url 或 -direct-url")
	}
	for i, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			hosts[i] = ip.String()
		} else {
			hosts[i] = strings.ToLower(host)
		}
	}
	slices.Sort(hosts)
	hosts = slices.Compact(hosts)
	pair, err := c.certificate(dir, hosts...)
	if err != nil {
		return nil, nil, nil, err
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, nil, nil, err
	}
	for _, host := range hosts {
		if err := leaf.VerifyHostname(host); err != nil {
			return nil, nil, nil, err
		}
	}
	return room, media, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}, nil
}

func listenDirect(origin string, identity *tls.Config) (net.Listener, error) {
	u, _ := url.Parse(origin)
	port := u.Port()
	if port == "" {
		port = "443"
	}
	listener, err := net.Listen("tcp6", net.JoinHostPort("::", port))
	if err != nil {
		return nil, err
	}
	return tls.NewListener(listener, identity), nil
}

// With an explicit public origin but no certificate files, remember a private,
// self-signed identity across restarts so a browser can remember its exception.
func (c directConfig) certificate(dir string, hosts ...string) (tls.Certificate, error) {
	if c.cert != "" || c.key != "" {
		return tls.LoadX509KeyPair(c.cert, c.key)
	}
	certDir := filepath.Join(dir, ".direct-tls")
	if err := os.MkdirAll(certDir, 0700); err != nil {
		return tls.Certificate{}, err
	}
	name := filepath.Join(certDir, fmt.Sprintf("%x.pem", sha256.Sum256([]byte(strings.Join(hosts, "\n")))))
	data, err := os.ReadFile(name)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return tls.Certificate{}, err
	}
	if !missing {
		pair, err := tls.X509KeyPair(data, data)
		if err != nil {
			return tls.Certificate{}, err
		}
		cert, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return tls.Certificate{}, err
		}
		if time.Now().Before(cert.NotAfter) {
			return pair, nil
		}
	}

	data, err = selfSignedPEM(hosts)
	if err != nil {
		return tls.Certificate{}, err
	}
	f, err := os.CreateTemp(certDir, ".cert-*")
	if err != nil {
		return tls.Certificate{}, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return tls.Certificate{}, err
	}
	if closeErr != nil {
		return tls.Certificate{}, closeErr
	}
	if missing {
		err = os.Link(f.Name(), name)
		if errors.Is(err, os.ErrExist) {
			return tls.LoadX509KeyPair(name, name)
		}
	} else {
		err = os.Rename(f.Name(), name)
	}
	if err != nil {
		return tls.Certificate{}, err
	}
	pair, err := tls.X509KeyPair(data, data)
	if err == nil {
		log.Printf("已为 %s 签发自签证书，SHA-256 指纹 %X", strings.Join(hosts, ", "), sha256.Sum256(pair.Certificate[0]))
	}
	return pair, err
}

func selfSignedPEM(hosts []string) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	cert := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: hosts[0]},
		NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(1, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	for _, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			cert.IPAddresses = append(cert.IPAddresses, ip)
		} else {
			cert.DNSNames = append(cert.DNSNames, host)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	return append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: private})...), nil
}
