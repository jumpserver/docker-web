package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJDMCManagedDefaultAndSNI(t *testing.T) {
	src := "[listener]\ntls_cert = '/var/lib/jumpgate/tls/server.crt' # installed\ntls_key=\"/var/lib/jumpgate/tls/server.key\"\n[[listener.sni]]\ntls_cert = '/var/lib/jumpgate/tls/server.crt'\n"
	id := strings.Repeat("a", 64)
	data, err := candidateTLS([]byte(src), id)
	if err != nil || bytes.Count(data, []byte(id)) != 2 || !bytes.HasSuffix(data, []byte("tls_cert = '/var/lib/jumpgate/tls/server.crt'\n")) {
		t.Fatalf("unexpected default certificate selection: %v", err)
	}
	if _, err := candidateTLS([]byte(strings.Replace(src, "tls_key=", "unrelated=", 1)), id); err == nil {
		t.Fatal("expected explicit conflict with a custom default key")
	}
}

func TestJDMCGenerationPointer(t *testing.T) {
	dir := t.TempDir()
	a, err := stagePair(dir, []byte("a"), []byte("first"))
	if err != nil {
		t.Fatal(err)
	}
	if same, err := stagePair(dir, []byte("a"), []byte("first")); err != nil || a != same {
		t.Fatal("generation not reusable")
	}
	b, err := stagePair(dir, []byte("b"), []byte("second"))
	if err != nil || a == b {
		t.Fatal("expected separate second generation")
	}
	for _, id := range []string{a, b, a} {
		if err := switchPair(dir, id); err != nil {
			t.Fatal(err)
		}
		stored, err := os.Readlink(filepath.Join(dir, "current"))
		if err != nil || stored != id {
			t.Fatal("failed to publish certificate pair")
		}
	}
	if err := switchPair(dir, "../other"); err == nil {
		t.Fatal("unsafe certificate pointer accepted")
	}
}

func TestPackagedListenersAndAccessLog(t *testing.T) {
	cfg, err := render(func(name string) string {
		return map[string]string{"JUMPGATE_COMPAT_PORTS": "1", "HTTPS_PORT": "9443"}[name]
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{`bind = "0.0.0.0:80"`, `https_bind = "0.0.0.0:443"`, `output = "file"`, `path = "/var/log/jumpgate/access.log"`} {
		if !bytes.Contains(cfg, []byte(text)) {
			t.Fatal("missing packaged setting", text)
		}
	}
	cfg, err = render(func(string) string { return "" })
	if err != nil || !bytes.Contains(cfg, []byte(`output = "stderr"`)) || bytes.Contains(cfg, []byte("/var/log/jumpgate")) {
		t.Fatal("standalone image must use its own log sink")
	}
}
