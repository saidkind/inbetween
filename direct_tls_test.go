package main

import (
	"bytes"
	"crypto/x509"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAutoCertificateSurvivesRestartAndMatchesDirectAddress(t *testing.T) {
	dir := t.TempDir()
	for _, host := range []string{"2001:db8::42", "movies.example.com"} {
		config := directConfig{}
		first, err := config.certificate(dir, host)
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(first.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := leaf.VerifyHostname(host); err != nil {
			t.Fatal(err)
		}
		second, err := config.certificate(dir, host)
		if err != nil || !bytes.Equal(first.Certificate[0], second.Certificate[0]) {
			t.Fatal("lost server identity on restart")
		}
	}
	files, err := filepath.Glob(filepath.Join(dir, ".direct-tls", "*.pem"))
	if err != nil || len(files) != 2 {
		t.Fatal("expected separate certificates for both hosts")
	}
	for _, file := range files {
		stat, err := os.Stat(file)
		if err != nil || (runtime.GOOS != "windows" && stat.Mode().Perm()&0077 != 0) {
			t.Fatal("insecure private key permissions")
		}
	}
}
