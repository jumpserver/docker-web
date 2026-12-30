package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestTLCPSourceIsAllOrNothing(t *testing.T) {
	dir := t.TempDir()
	if b, err := gmBundle(dir); err != nil || b != nil {
		t.Fatal("empty directory must not enable TLCP")
	}
	for i, f := range gmSources {
		data := []byte(f)
		if i%2 == 0 {
			data = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: data})
		}
		if err := os.WriteFile(filepath.Join(dir, f), data, 0600); err != nil {
			t.Fatal(err)
		}
		if i < 3 {
			if _, err := gmBundle(dir); err == nil {
				t.Fatal("partial source accepted")
			}
		}
	}
	b, err := gmBundle(dir)
	if err != nil || len(b) != 4 {
		t.Fatalf("source bundle: %v", err)
	}
	link := filepath.Join(dir, gmSources[0])
	if err = os.Rename(link, link+".v2"); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(gmSources[0]+".v2", link); err != nil {
		t.Fatal(err)
	}
	if renewed, err := gmBundle(dir); err != nil || !bytes.Equal(renewed[0], b[0]) {
		t.Fatal("internal renewal link failed", err)
	}
	if err = os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("../outside", link); err != nil {
		t.Fatal(err)
	}
	if _, err = gmBundle(dir); err == nil {
		t.Fatal("external link accepted")
	}
}

func TestTLCPGenerationIsImmutableAndSeparateFromOrdinaryTLS(t *testing.T) {
	dir := t.TempDir()
	original, err := stagePair(dir, []byte("crt"), []byte("key"))
	if err != nil {
		t.Fatal(err)
	}
	if err = switchPair(dir, original); err != nil {
		t.Fatal(err)
	}
	files := [][]byte{[]byte("sign"), []byte("sk"), []byte("enc"), []byte("ek")}
	id, err := stageFiles(dir, gmNames, files)
	if err != nil || id != fmt.Sprintf("%x", sha256.Sum256(bytes.Join(files, []byte{0}))) {
		t.Fatal("installer generation differs", err)
	}
	if err = switchGeneration(dir, "tlcp", id); err != nil {
		t.Fatal(err)
	}
	if previous, err := os.Readlink(filepath.Join(dir, "current")); err != nil || previous != original {
		t.Fatal("ordinary TLS changed")
	}
	for i, name := range gmNames {
		got, err := os.ReadFile(filepath.Join(dir, "tlcp", name))
		if err != nil || !bytes.Equal(got, files[i]) {
			t.Fatal("files mixed", name)
		}
	}
	if _, err = stageFiles(dir, gmNames, files); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, id, gmNames[0]), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = stageFiles(dir, gmNames, files); err == nil {
		t.Fatal("corrupt generation accepted")
	}
}

func TestTLCPStatusRequiresActiveGateway(t *testing.T) {
	t.Setenv("JUMPGATE_TLCP_DIR", tlcpDirectory)
	t.Setenv("JMS_WEB_ENGINE", "nginx")
	t.Setenv("HTTPS_PORT", "443")
	if tlcpStatus() == nil {
		t.Fatal("NGINX advertised managed TLCP")
	}
	t.Setenv("JMS_WEB_ENGINE", "jumpgate")
	t.Setenv("HTTPS_PORT", "0")
	if tlcpStatus() == nil {
		t.Fatal("HTTP only gateway advertised managed TLCP")
	}
}
