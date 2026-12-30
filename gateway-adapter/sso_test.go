package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConsoleSSO(t *testing.T) {
	for _, bad := range []string{"http://example.org", "https://example.org/", "https://example.org:443",
		"https://user@example.org", "https://EXAMPLE.org", "https://a:0", "https://a?b", "https://a:65536", "https://"} {
		if checkOrigin(bad) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	settings := map[string]string{"USE_XPACK": "1"}
	renderConfig := func() ([]byte, error) { return render(func(k string) string { return settings[k] }) }
	disabled, err := renderConfig()
	if err != nil || bytes.Contains(disabled, []byte(consoleAddress)) {
		t.Fatal("console upstream present without an origin")
	}
	settings["JUMPGATE_SSO_ORIGIN"] = "https://console.example:9443"
	cfg, err := renderConfig()
	if err != nil || !strings.Contains(string(cfg), `path_prefix = "/jumpgate"`) ||
		!bytes.Contains(cfg, []byte("strip_prefix = true")) || !bytes.Contains(cfg, []byte(consoleAddress)) {
		t.Fatal("missing console mount")
	}
	if bytes.Contains(ssoConfig(settings["JUMPGATE_SSO_ORIGIN"]), []byte("password")) {
		t.Fatal("SSO config includes local login")
	}
	settings["USE_XPACK"] = "0"
	if _, err := renderConfig(); err == nil {
		t.Fatal("accepted SSO without enterprise Core")
	}
}

func TestInvalidCandidateCannotReplaceConfiguration(t *testing.T) {
	file := filepath.Join(t.TempDir(), "gateway.toml")
	if err := initialize(file, true); err != nil {
		t.Fatal(err)
	}
	old, _ := os.ReadFile(file)
	t.Setenv("GZIP", "off")
	if err := initializeWithCheck(file, true, func([]byte) error { return os.ErrInvalid }); err == nil {
		t.Fatal("validation failure ignored")
	}
	for _, name := range []string{file, file + ".installer-defaults"} {
		got, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(old, got) {
			t.Fatal("previous settings changed")
		}
	}
}
