package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestHealthProfiles(t *testing.T) {
	t.Setenv("USE_XPACK", "1")
	t.Setenv("JUMPGATE_SSO_ORIGIN", "https://example.org")
	t.Setenv("JUMPGATE_COMPONENT_LAYOUT", "consolidated")
	for _, enabled := range []bool{false, true} {
		doc, err := renderTemplate(os.Getenv, enabled)
		if err != nil {
			t.Fatal(err)
		}
		var config struct {
			Pools map[string]struct {
				Check map[string]any `toml:"health_check"`
			} `toml:"upstreams"`
		}
		if err := toml.Unmarshal(doc, &config); err != nil {
			t.Fatal(err)
		}
		paths := map[string]any{"core": "/api/health/", "koko": "/koko/health/", "kael": "/kael/health/ready", "razor": "/razor/health/", "nec": "/nec/health/", "jms-adapter": "/healthz", "console": nil}
		if len(paths) != len(config.Pools) {
			t.Fatal(config.Pools)
		}
		for id, path := range paths {
			probe := config.Pools[id].Check
			if !enabled {
				if probe != nil {
					t.Fatal("unsupported probe on old release", id)
				}
				continue
			}
			if probe["path"] != path || (probe["json_true"] == "status") != (id == "core") ||
				probe["interval_ms"] != int64(10000) || probe["timeout_ms"] != int64(3000) ||
				probe["failures"] != int64(3) || probe["successes"] != int64(2) {
				t.Fatal(id, probe)
			}
		}
	}
	recorder := httptest.NewRecorder()
	(&site{}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recorder.Code != 204 || recorder.Body.Len() != 0 {
		t.Fatal(recorder.Code)
	}
}

func TestHealthUpgrade(t *testing.T) {
	t.Setenv("USE_XPACK", "1")
	t.Setenv("JUMPGATE_COMPONENT_LAYOUT", "consolidated")
	t.Setenv("JUMPGATE_SSO_ORIGIN", "https://example.org")
	legacy, err := renderTemplate(os.Getenv, false)
	if err != nil {
		t.Fatal(err)
	}
	current, err := renderTemplate(os.Getenv, true)
	if err != nil {
		t.Fatal(err)
	}
	custom := bytes.Replace(legacy, []byte("http://koko:5000"), []byte("http://custom:5000"), 1)
	custom = append(custom, []byte(`
[upstreams.core.health_check]
path="/custom"
[[routes]]
id="private"
host="*"
path_prefix="/private-test"
upstream="core"
[[routes.waf_rules]]
id="private-guard"
action="block"
conditions=[{field="path",op="equals",value="/private-test"}]
[web]
password="local-fixture-password-preserved"
`)...)
	path := filepath.Join(t.TempDir(), "gateway.toml")
	defaults := path + ".installer-defaults"
	write := func(p string, b []byte) {
		t.Helper()
		if err := os.WriteFile(p, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(p string) []byte {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	write(path, custom)
	write(defaults, legacy)
	var candidate []byte
	check := func(b []byte) error { candidate = bytes.Clone(b); return nil }
	if err := initializeWithCheck(path, false, check); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(custom, read(path)) || !bytes.Equal(legacy, read(defaults)) {
		t.Fatal("preflight modified live files")
	}
	if !bytes.HasPrefix(candidate, custom) || bytes.Contains(candidate, []byte("[upstreams.koko.health_check]")) ||
		bytes.Count(candidate, []byte("[upstreams.core.health_check]")) != 1 ||
		!bytes.Contains(candidate, []byte("[upstreams.kael.health_check]")) {
		t.Fatal("expected only additive changes on unmodified pools")
	}
	if binary := os.Getenv("JUMPGATE_TEST_BINARY"); binary != "" {
		checkMigratedHealthWithGateway(t, binary, candidate)
	}
	rejected := errors.New("validation rejected")
	if err := initializeWithCheck(path, true, func([]byte) error { return rejected }); !errors.Is(err, rejected) || !bytes.Equal(custom, read(path)) || !bytes.Equal(legacy, read(defaults)) {
		t.Fatal("validation failure did not preserve files", err)
	}
	for i := 0; i < 2; i++ {
		if err := initialize(path, true); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(candidate, read(path)) || !bytes.Equal(current, read(defaults)) {
			t.Fatal("non-idempotent migration")
		}
		// Retry an interrupted defaults write.
		if i == 0 {
			write(defaults, legacy)
		}
	}
	// Explicitly disabling a probe after upgrade must survive restarts.
	write(path, custom)
	if err := initialize(path, true); err != nil || !bytes.Equal(custom, read(path)) {
		t.Fatal("reactivated checks", err)
	}
}

// Replace only the mounts and Docker DNS names missing outside the EE container.
func checkMigratedHealthWithGateway(t *testing.T, binary string, candidate []byte) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var grants []string
	for _, dir := range []string{"lina", "luna", "player", "jumpserver/data", "jumpserver/data/static", "jumpserver/data/.well-known", "download", "waf.d"} {
		path := filepath.Join(root, dir)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if dir != "waf.d" {
			grants = append(grants, path)
		}
	}
	t.Setenv("JUMPGATE_STATIC_ROOTS", strings.Join(grants, string(os.PathListSeparator)))
	source := strings.ReplaceAll(string(candidate), `root = "/opt/`, `root = "`+root+"/")
	for _, host := range []string{"core", "koko", "razor", "custom"} {
		source = strings.ReplaceAll(source, "http://"+host+":", "http://localhost:")
	}
	write := func(p, data string) string {
		t.Helper()
		file := filepath.Join(root, p)
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	write("waf.d/core.toml", `[[route_security.core-api.waf_rules]]
id="api-guard"
action="block"
conditions=[{field="path",op="equals",value="/api/private"}]
`)
	file := write("proxy.toml", "includes = [\"waf.d/core.toml\"]\n"+source)
	proposal, err := writeCandidate(file, []byte("includes = [\"waf.d/core.toml\"]\n"+source))
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(proposal)
	if filepath.Dir(proposal) != root {
		t.Fatal("wrong include base for gateway preflight")
	}
	cmd := exec.Command(binary, "check", "--print", proposal)
	flat, err := cmd.Output()
	if err != nil {
		t.Fatalf("compile migrated gateway: %v", err)
	}
	for _, expected := range []string{"private-guard", "api-guard", "/custom", "/kael/health/ready"} {
		if !bytes.Contains(flat, []byte(expected)) {
			t.Fatalf("missing %s", expected)
		}
	}
	if bytes.Contains(flat, []byte("local-fixture-password-preserved")) {
		t.Fatal("printed private console password")
	}
	if err := exec.Command(binary, "check", write("candidate.toml", string(flat))).Run(); err != nil {
		t.Fatal(err)
	}
}
