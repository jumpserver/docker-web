package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyEnvironmentDefaults(t *testing.T) {
	t.Setenv("JUMPWAF_TRUSTED_PROXIES", "192.0.2.1/32")
	t.Setenv("JUMPGATE_TRUSTED_PROXIES", "")
	t.Setenv("JUMPWAF_LOG_RETENTION_DAYS", "30")
	t.Setenv("JUMPGATE_LOG_RETENTION_DAYS", "")
	if err := os.Unsetenv("JUMPGATE_LOG_RETENTION_DAYS"); err != nil {
		t.Fatal(err)
	}
	if err := importLegacyEnvironment(); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("JUMPGATE_TRUSTED_PROXIES") != "" || os.Getenv("JUMPGATE_LOG_RETENTION_DAYS") != "30" {
		t.Fatal("explicit override lost or legacy setting ignored")
	}
}

func TestPilotCustomPolicy(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "enabled"}[enabled], func(t *testing.T) {
			t.Setenv("USE_XPACK", "1")
			t.Setenv("JUMPGATE_STREAMS", combinedListeners)
			t.Setenv("JUMPGATE_SSO_ORIGIN", map[bool]string{false: "", true: "https://example.org"}[enabled])
			current, err := render(os.Getenv)
			if err != nil {
				t.Fatal(err)
			}
			old := strings.Replace(string(current), legacyConsoleRoute(enabled), "", 1)
			old = strings.ReplaceAll(old, "/jumpgate", "/jumpwaf")
			custom := "\n# operator-defined route\n[[routes]]\nid='owned'\nhost='*'\npath_prefix='/manual'\nresponse={status=403,body='/jumpwaf must stay'}\n"
			policy := old + custom
			path := filepath.Join(t.TempDir(), "gateway.toml")
			save := func(file, text string) {
				if err := os.WriteFile(file, []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			get := func(file string) string {
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			}
			save(path, policy)
			save(path+".installer-defaults", old)
			if err := initialize(path, false); err != nil || get(path) != policy || get(path+".installer-defaults") != old {
				t.Fatalf("preflight changed the source or failed: %v", err)
			}
			if err := initialize(path, true); err != nil {
				t.Fatal(err)
			}
			migrated := get(path)
			if !strings.Contains(migrated, custom) || !strings.Contains(migrated, `path_prefix = "/jumpgate"`) || strings.Count(migrated, "gateway-console-legacy") != 1 || get(path+".installer-defaults") != string(current) {
				t.Fatal("custom policy was not preserved")
			}
			if strings.Contains(migrated, "status = 307") != enabled {
				t.Fatal("redirect requires SSO")
			}
			save(path+".installer-defaults", old)
			if err := initialize(path, true); err != nil || get(path) != migrated {
				t.Fatalf("interrupted migration failed: %v", err)
			}
			if _, ok := migrateLegacyConsole([]byte(policy), append([]byte(old), '#'), current, enabled); ok {
				t.Fatal("accepted unrelated baseline changes")
			}
			if _, ok := migrateLegacyConsole(bytes.ReplaceAll([]byte(policy), []byte("/jumpwaf"), []byte("/custom")), []byte(old), current, enabled); ok {
				t.Fatal("accepted changed mount")
			}
		})
	}
}
