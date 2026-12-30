package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestJDMCServerName(t *testing.T) {
	for _, tc := range []struct{ layout, override, want string }{
		{"", "", "host.docker.internal"},
		{"consolidated", "", "jdmc.host.internal"},
		{"consolidated", "jdmc.example.org", "jdmc.example.org"},
		{"", "jdmc.example.org", "jdmc.example.org"},
	} {
		t.Setenv("JUMPGATE_COMPONENT_LAYOUT", tc.layout)
		t.Setenv("JUMPGATE_JDMC_SERVER_NAME", tc.override)
		if got := jdmcServerName(); got != tc.want {
			t.Fatalf("layout %q override %q: got %q, want %q", tc.layout, tc.override, got, tc.want)
		}
	}
}

func TestJdmcUsesInstalledIdentity(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "jdmc.crt")
	cert := srv.Certificate()
	state := tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}
	cfg := jdmcTLS(path, "host.docker.internal")
	if err := cfg.VerifyConnection(state); err == nil {
		t.Fatal("untrusted JDMC certificate accepted")
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cfg.VerifyConnection(state); err != nil {
		t.Fatal(err)
	}
	expired := *cert
	expired.NotAfter = time.Now().Add(-time.Hour)
	if err := cfg.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{&expired}}); err == nil {
		t.Fatal("expired pinned identity accepted")
	}
}
