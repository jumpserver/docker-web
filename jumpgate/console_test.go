package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestTemplateUpdateKeepsLocalConsoleSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.toml")
	t.Setenv("CLIENT_MAX_BODY_SIZE", "2m")
	if err := initialize(path, true); err != nil {
		t.Fatal(err)
	}
	template, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	web := []byte("\n[web]\npassword = 'test-only'\n# private network\nbind = '192.0.2.1:39091'\n")
	if err = os.WriteFile(path, append(bytes.Clone(template), web...), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIENT_MAX_BODY_SIZE", "3m")
	for _, apply := range []bool{false, true} {
		if err = initialize(path, apply); err != nil {
			t.Fatal(err)
		}
	}
	active, err := os.ReadFile(path)
	if err != nil || !bytes.HasSuffix(active, web) || bytes.Equal(active[:len(active)-len(web)], template) {
		t.Fatal("updated template must retain local console settings verbatim")
	}
	baseline, err := os.ReadFile(path + ".installer-defaults")
	if err != nil || !bytes.Equal(append(bytes.Clone(baseline), web...), active) {
		t.Fatal("only the active configuration should include private console settings")
	}
}

func TestConsoleInitializationWithJumpGate(t *testing.T) {
	binary := os.Getenv("JUMPGATE_TEST_BINARY")
	if binary == "" {
		t.Skip("set JUMPGATE_TEST_BINARY to test against the Rust CLI")
	}
	path := filepath.Join(t.TempDir(), "gateway.toml")
	handoff, err := os.OpenFile(filepath.Join(filepath.Dir(path), "initial-password"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer handoff.Close()
	t.Setenv("CLIENT_MAX_BODY_SIZE", "2m")
	if err := initialize(path, true); err != nil {
		t.Fatal(err)
	}
	read := func(p string) []byte {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	prepare := func(port string) {
		t.Helper()
		if err := prepareConsole(path, binary, port, handoff); err != nil {
			t.Fatal(err)
		}
	}
	baseline := read(path + ".installer-defaults")
	// This installer template binds its HTTP listener on 8080 unless
	// packaging compatibility mode selected port 80.
	conflict := "8080"
	if os.Getenv("JUMPGATE_COMPAT_PORTS") == "1" {
		conflict = "80"
	}
	if err := prepareConsole(path, binary, conflict, handoff); err == nil || !bytes.Equal(read(path), baseline) {
		t.Fatal("a conflicting installer port must fail without changing the active configuration")
	}
	prepare("39117")
	first := read(path)
	settings := consoleSuffix(first, baseline)
	password := regexp.MustCompile(`password(_hash)? = "[^"]+"`).Find(settings)
	if len(password) == 0 || !bytes.Contains(settings, []byte(`bind = "127.0.0.1:39117"`)) {
		t.Fatal("missing initial bind or private password")
	}
	firstHandoff := read(handoff.Name())
	if bytes.HasPrefix(password, []byte("password_hash")) {
		if !regexp.MustCompile(`^[0-9a-f]{64}\n$`).Match(firstHandoff) || bytes.Contains(first, bytes.TrimSpace(firstHandoff)) {
			t.Fatal("expected only the verifier in the config and a new password in the handoff")
		}
	} else if len(firstHandoff) != 0 {
		t.Fatal("legacy initializer unexpectedly produced a handoff")
	}
	prepare("39118")
	if !bytes.Equal(first, read(path)) || !bytes.Equal(firstHandoff, read(handoff.Name())) {
		t.Fatal("second startup must preserve local settings")
	}
	t.Setenv("CLIENT_MAX_BODY_SIZE", "3m")
	for _, apply := range []bool{false, true} {
		if err := initialize(path, apply); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.HasSuffix(read(path), settings) || bytes.Contains(read(path+".installer-defaults"), password) {
		t.Fatal("template migration must retain settings only in the active configuration")
	}
	// The installer must respect an operator's TOML syntax and bind address.
	custom := []byte("web = { bind = '192.0.2.1:39099' }\n" + string(baseline))
	if err := os.WriteFile(path, custom, 0600); err != nil {
		t.Fatal(err)
	}
	prepare("39118")
	active := read(path)
	if !bytes.Contains(active, []byte("192.0.2.1:39099")) || bytes.Contains(active, []byte("39118")) || !regexp.MustCompile(`[0-9a-f]{64}`).Match(active) {
		t.Fatal("unable to initialize an existing inline web table")
	}
}

func TestLegacyConsoleDoesNotChangeConfiguration(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "legacy")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\necho 'jumpgate web --listen ADDR'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "gateway.toml")
	if err := prepareConsole(path, binary, "39090", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("legacy configuration should be untouched")
	}
}

func TestConsoleInputProjectsOnlyPrivateWebSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.toml")
	source := []byte("web = { bind = '[::1]:1', password = 'a#b=c' }\n[workers.test]\nscript = 'unrelated-business-data'\n")
	if err := os.WriteFile(path, source, 0600); err != nil {
		t.Fatal(err)
	}
	projected, err := consoleInput(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(projected, []byte("127.0.0.1:2")) || !bytes.Contains(projected, []byte("a#b=c")) || bytes.Contains(projected, []byte("unrelated-business-data")) {
		t.Fatal("unexpected web projection")
	}
	source = []byte("web = { bind = '[::1]:1', password_hash = 'verifier', public_origin = 'https://console.example', prometheus_token_sha256 = 'digest', vpn_status_file = '/run/jumpwaf-vpn/status.json' }\n")
	if err := os.WriteFile(path, source, 0600); err != nil {
		t.Fatal(err)
	}
	projected, err = consoleInput(path)
	if err != nil || !bytes.Contains(projected, []byte("verifier")) || !bytes.Contains(projected, []byte("https://console.example")) || !bytes.Contains(projected, []byte("digest")) || !bytes.Contains(projected, []byte("/run/jumpwaf-vpn/status.json")) {
		t.Fatal("missing web settings")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := consoleInput(path); err == nil {
		t.Fatal("world-readable credentials accepted")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[web]\npassword=\"secret-value"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := consoleInput(path); err == nil || strings.Contains(err.Error(), "secret-value") {
		t.Fatal("parser must report a generic error")
	}
}
