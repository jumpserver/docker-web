package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivateAdapter(t *testing.T) {
	base := t.TempDir()
	if e := os.Mkdir(filepath.Join(base, "media"), 0755); e != nil {
		t.Fatal(e)
	}
	for p, data := range map[string]string{"media/session.rdp": "0123456789", "secret": "nonpublic"} {
		if e := os.WriteFile(filepath.Join(base, p), []byte(data), 0644); e != nil {
			t.Fatal(e)
		}
	}
	if err := os.Symlink("../secret", filepath.Join(base, "media", "outside")); err != nil {
		t.Fatal(err)
	}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			http.Error(w, "denied", 403)
			return
		}
		w.Header().Set("X-Accel-Redirect", "/private-media/"+r.URL.Query().Get("file"))
		w.Header().Set("Content-Disposition", "attachment; filename=recording")
	}))
	defer core.Close()
	s := &site{media: directory(filepath.Join(base, "media"))}
	s.core = s.backend(core.URL, true, nil)
	gateway := httptest.NewServer(s)
	defer gateway.Close()
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	for _, tc := range []struct {
		path, bearer, ranges string
		code                 int
		body                 string
	}{
		{"/", "", "", 404, ""}, {"/ui/", "", "", 404, ""}, {"/web/health/", "", "", 404, ""}, {"/api/health/", "", "", 404, ""},
		{"/private-media/session.rdp", "", "", 404, ""},
		{"/media/download?file=session.rdp", "", "", 403, ""}, {"/media/download?file=session.rdp", "fixture", "bytes=2-5", 206, "2345"},
		{"/media/download?file=outside", "fixture", "", 404, ""}, {"/media/download?file=..%2Fsecret", "fixture", "", 502, ""},
	} {
		req, _ := http.NewRequest("GET", gateway.URL+tc.path, nil)
		if tc.bearer != "" {
			req.Header.Set("Authorization", "Bearer "+tc.bearer)
		}
		req.Header.Set("Range", tc.ranges)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != tc.code || tc.body != "" && string(body) != tc.body || res.Header.Get("X-Accel-Redirect") != "" {
			t.Errorf("%s: %d %q", tc.path, res.StatusCode, body)
		}
		if res.StatusCode == 206 && (res.Header.Get("Content-Disposition") == "" || res.Header.Get("Content-Range") != "bytes 2-5/10") {
			t.Error("missing authorized download metadata")
		}
	}
}
func TestInstallerDefaults(t *testing.T) {
	values := map[string]string{"USE_XPACK": "1", "HTTPS_PORT": "9443", "CORE_ENABLED": "1", "KAEL_ENABLED": "0", "RAZOR_ENABLED": "0", "CLIENT_MAX_BODY_SIZE": "4g", "USE_LB": "0", "JUMPGATE_TRUSTED_PROXIES": "10.0.1.0/24"}
	cfg, err := render(func(k string) string { return values[k] })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"0.0.0.0:8443"`, "redirect_http_to_https_port = 9443", "4294967296", `"10.0.1.0/24"`, `path_prefix = "/jdmc"`} {
		if !strings.Contains(string(cfg), want) {
			t.Error(want)
		}
	}
	for _, name := range []string{"kael", "razor", "nec"} {
		if strings.Contains(string(cfg), `path_prefix = "/`+name+`"`) || strings.Contains(string(cfg), "[upstreams."+name+"]") {
			t.Errorf("disabled component %s rendered", name)
		}
	}
}

func TestConsolidatedPortalRouting(t *testing.T) {
	settings := map[string]string{"JUMPGATE_COMPONENT_LAYOUT": "consolidated", "USE_XPACK": "1"}
	for _, tc := range []struct {
		layout, koko, kaelHost string
		chen, oauthDiscovery   bool
	}{
		{"consolidated", "1", "koko:8083", false, true},
		{"consolidated", "0", "", false, true},
		{"", "1", "kael:8083", true, false},
	} {
		settings["JUMPGATE_COMPONENT_LAYOUT"], settings["KOKO_ENABLED"] = tc.layout, tc.koko
		cfg, err := render(func(k string) string { return settings[k] })
		if err != nil {
			t.Fatal(err)
		}
		got := string(cfg)
		if strings.Contains(got, "[upstreams.kael]") != (tc.kaelHost != "") ||
			(tc.kaelHost != "" && !strings.Contains(got, "http://"+tc.kaelHost)) ||
			!strings.Contains(got, "[upstreams.nec]\nendpoints = [\"http://razor:8085\"]\nrefresh_dns = true") ||
			!strings.Contains(got, "path_prefix = \"/nec\"\nupstream = \"nec\"") ||
			strings.Contains(got, "http://chen:8082") != tc.chen ||
			strings.Contains(got, "path_prefix = \"/.well-known/oauth-authorization-server\"\nexact_path = true\nupstream = \"core\"") != tc.oauthDiscovery {
			t.Errorf("unexpected portal routing for layout %q, KoKo %s", tc.layout, tc.koko)
		}
	}
}

func TestCoreTCPPortPlan(t *testing.T) {
	settings := map[string]string{
		"BROTLI": "on", "USE_IPV6": "1", "JUMPGATE_COMPAT_PORTS": "1",
		"JUMPGATE_PUBLISHED_HTTP_PORT": "127.0.0.1:9080",
		"JUMPGATE_TCP_STREAMS":         `[{"name":"koko-ssh","display_name":"SSH 与 SFTP","service":"koko","port":2222,"published_address":"[::1]:22022"},{"name":"postgresql","display_name":"PostgreSQL","service":"postgresql","port":5432,"published_address":"127.0.0.1:5432"}]`,
	}
	cfg, err := render(func(key string) string { return settings[key] })
	if err != nil {
		t.Fatal(err)
	}
	result := string(cfg)
	for _, want := range []string{`display_name = "域名与证书验证"`, "brotli = true", `published_address = "127.0.0.1:9080"`, `bind = "[::]:2222"`, `published_address = "[::1]:22022"`, `endpoints = ["koko:2222"]`, `endpoints = ["postgresql:5432"]`, `published_address = "127.0.0.1:5432"`} {
		if !strings.Contains(result, want) {
			t.Errorf("rendered config missing %s", want)
		}
	}
	ssh, db, ok := strings.Cut(result, `[streams."postgresql"]`)
	if !ok || !strings.Contains(ssh, `proxy_protocol = "v1"`) || strings.Contains(db, "proxy_protocol") || !strings.Contains(db, "refresh_dns = true") {
		t.Fatal("SSH must carry client addresses; the database must accept a normal startup packet")
	}
	p := filepath.Join(t.TempDir(), "gateway.toml")
	old := []byte("# operator-managed TCP-less gateway")
	if err = os.WriteFile(p, old, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JUMPGATE_TCP_STREAMS", settings["JUMPGATE_TCP_STREAMS"])
	if initialize(p, false) == nil {
		t.Fatal("untracked old route configuration must require a merge before transfer")
	}
	active, err := os.ReadFile(p)
	if err != nil || string(active) != string(old) {
		t.Fatal("preflight modified the active configuration")
	}
	candidate, err := os.ReadFile(p + ".installer-candidate")
	if err != nil || !strings.Contains(string(candidate), `[streams."koko-ssh"]`) {
		t.Fatal("missing stream migration candidate")
	}
}

func TestPortPlanUsesExplicitProxyProtocol(t *testing.T) {
	for _, tc := range []struct {
		plan  string
		proxy bool
		valid bool
	}{
		{`[{"name":"example","service":"example","port":2022,"proxy_protocol":"v1"}]`, true, true},
		{`[{"name":"koko-ssh","service":"koko","port":2222,"proxy_protocol":"off"}]`, false, true},
		{`[{"name":"example","service":"example","port":2022,"proxy_protocol":"unknown"}]`, false, false},
	} {
		cfg, err := render(func(key string) string {
			if key == "JUMPGATE_TCP_STREAMS" {
				return tc.plan
			}
			return ""
		})
		if (err == nil) != tc.valid || bytes.Contains(cfg, []byte(`proxy_protocol = "v1"`)) != tc.proxy {
			t.Errorf("unexpected plan outcome: %s, err=%v", tc.plan, err)
		}
	}
}

func TestPortPlanSeparatesIncomingAndOutgoingIdentities(t *testing.T) {
	settings := map[string]string{"JUMPGATE_TCP_STREAMS": `[{"name":"magnus-database","service":"magnus","port":5525,"upstream_host":"magnus-jumpwaf","proxy_protocol":"v1","proxy_protocol_trusted_cidrs":["192.0.2.1/32","2001:db8::1/128"]},{"name":"other","service":"other","port":3200}]`}
	cfg, err := render(func(k string) string { return settings[k] })
	if err != nil {
		t.Fatal(err)
	}
	db, other, ok := strings.Cut(string(cfg), `[streams."other"]`)
	if !ok || !strings.Contains(db, `endpoints = ["magnus-jumpwaf:5525"]`) ||
		!strings.Contains(db, `proxy_protocol = "v1"`) ||
		!strings.Contains(db, `proxy_protocol_trusted_cidrs = ["192.0.2.1/32", "2001:db8::1/128"]`) ||
		strings.Contains(other, "proxy_protocol") || strings.Contains(db, "[forwarding]") {
		t.Fatal("per-listener TCP trust or backend identity was not preserved")
	}
}

func TestAccessLogLimits(t *testing.T) {
	settings := map[string]string{"JUMPGATE_COMPAT_PORTS": "1", "JUMPGATE_LOG_MAX_SIZE_MIB": "8", "JUMPGATE_LOG_ROTATE_SECONDS": "600", "JUMPGATE_LOG_RETENTION_DAYS": "7"}
	get := func(key string) string { return settings[key] }
	conf, err := render(get)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"max_size_bytes = 8388608", "rotate_interval_seconds = 600", "retention_days = 7"} {
		if !bytes.Contains(conf, []byte(want)) {
			t.Fatal(want)
		}
	}
	settings["JUMPGATE_LOG_RETENTION_DAYS"] = "0"
	if _, err = render(get); err == nil {
		t.Fatal("zero retention accepted")
	}
}

func TestAccessLogBudget(t *testing.T) {
	settings := map[string]string{"JUMPGATE_COMPAT_PORTS": "1"}
	get := func(key string) string { return settings[key] }
	legacy, err := render(get)
	if err != nil || bytes.Contains(legacy, []byte("max_total_")) {
		t.Fatalf("unset budget changed the legacy template: %v", err)
	}
	settings["JUMPGATE_LOG_MAX_TOTAL_MIB"] = "16777216"
	settings["JUMPGATE_LOG_MAX_TOTAL_FILES"] = "2"
	conf, err := render(get)
	if err != nil || !bytes.Contains(conf, []byte("max_total_bytes = 17592186044416\n")) ||
		!bytes.Contains(conf, []byte("max_total_files = 2\n")) {
		t.Fatalf("budget boundary not rendered: %v", err)
	}
	for _, tc := range []struct{ key, value string }{
		{"JUMPGATE_LOG_MAX_TOTAL_MIB", "16777217"},
		{"JUMPGATE_LOG_MAX_TOTAL_MIB", "0"},
		{"JUMPGATE_LOG_MAX_TOTAL_FILES", "1"},
		{"JUMPGATE_LOG_MAX_TOTAL_FILES", "1000001"},
	} {
		previous := settings[tc.key]
		settings[tc.key] = tc.value
		if _, err = render(get); err == nil {
			t.Errorf("%s accepted %s", tc.key, tc.value)
		}
		settings[tc.key] = previous
	}
}

func TestConditionalAndHead(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.js"), []byte("test-js"), 0644); err != nil {
		t.Fatal(err)
	}
	root := directory(dir)
	h := httptest.NewRecorder()
	if !servePrivateFile(h, httptest.NewRequest("HEAD", "/main.js", nil), root, "main.js") || h.Code != 200 || h.Body.Len() != 0 || h.Header().Get("Content-Length") != "7" {
		t.Fatal("HEAD must return metadata without payload")
	}
	req := httptest.NewRequest("GET", "/main.js", nil)
	req.Header.Set("If-None-Match", h.Header().Get("ETag"))
	h = httptest.NewRecorder()
	servePrivateFile(h, req, root, "main.js")
	if h.Code != 304 || h.Body.Len() != 0 {
		t.Fatal("matching ETag must give 304")
	}
}

func TestPreserveGatewayEdits(t *testing.T) {
	p := filepath.Join(t.TempDir(), "gateway.toml")
	t.Setenv("CLIENT_MAX_BODY_SIZE", "1m")
	if e := initialize(p, true); e != nil {
		t.Fatal(e)
	}
	first, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	edited := append([]byte("# operator policy\n"), first...)
	if e := os.WriteFile(p, edited, 0600); e != nil {
		t.Fatal(e)
	}
	if e := initialize(p, true); e != nil {
		t.Fatal(e)
	}
	now, _ := os.ReadFile(p)
	if string(now) != string(edited) {
		t.Fatal("operator route overwritten")
	}
	t.Setenv("CLIENT_MAX_BODY_SIZE", "2m")
	if e := initialize(p, true); e == nil {
		t.Fatal("expected explicit conflict")
	}
	now, _ = os.ReadFile(p)
	candidate, _ := os.ReadFile(p + ".installer-candidate")
	if string(now) != string(edited) || !strings.Contains(string(candidate), "2097152") {
		t.Fatal("lost config or missing candidate")
	}
}

func TestUpgradeLegacyPortal(t *testing.T) {
	old := []byte("[upstreams.web-files]\nendpoints = [\"http://127.0.0.1:51980\"]\n\n[[routes]]\nid = \"web-portal\"\nhost = \"*\"\npath_prefix = \"/\"\nupstream = \"web-files\"\n")
	for _, tc := range []struct {
		name                           string
		haveBaseline, edited, conflict bool
	}{{"unchanged installer defaults", true, false, false}, {"operator edits", true, true, true}, {"missing baseline", false, false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "gateway.toml")
			content := string(old)
			if tc.edited {
				content += "\n[routes.policy]\nmax_body_bytes = 4096\n"
			}
			if err := os.WriteFile(p, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.haveBaseline {
				if err := os.WriteFile(p+".installer-defaults", old, 0600); err != nil {
					t.Fatal(err)
				}
			}
			preflight := initialize(p, false)
			before, readErr := os.ReadFile(p)
			if readErr != nil || string(before) != content || (preflight != nil) != tc.conflict {
				t.Fatalf("preflight changed live configuration or missed conflict: %v", preflight)
			}
			err := initialize(p, true)
			active, readErr := os.ReadFile(p)
			if readErr != nil || (err != nil) != tc.conflict {
				t.Fatalf("active read: %v, initialize: %v", readErr, err)
			}
			if tc.conflict {
				candidate, err := os.ReadFile(p + ".installer-candidate")
				if string(active) != content || err != nil || !strings.Contains(string(candidate), "[routes.static_files]") {
					t.Fatal("legacy config must be preserved alongside a native candidate")
				}
				return
			}
			baseline, err := os.ReadFile(p + ".installer-defaults")
			if err != nil || string(baseline) != string(active) || strings.Contains(string(active), "web-files") || !strings.Contains(string(active), "[routes.static_files]") {
				t.Fatal("unchanged legacy configuration and baseline must upgrade together")
			}
		})
	}
}

func TestMappedAddressesAndProxyTrust(t *testing.T) {
	settings := map[string]string{"USE_LB": "0", "JUMPGATE_COMPAT_PORTS": "1",
		"HTTP_PORT": "127.0.0.1:8888", "HTTPS_PORT": "[2001:db8::1]:19443",
		"JUMPGATE_TRUSTED_PROXIES": "192.0.2.12/32, 2001:db8::/64"}
	get := func(k string) string { return settings[k] }
	got, err := render(get)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`bind = "0.0.0.0:80"`, `published_address = "127.0.0.1:8888"`,
		`https_published_address = "[2001:db8::1]:19443"`, "redirect_http_to_https_port = 19443",
		`trusted_proxies = ["192.0.2.12/32", "2001:db8::/64"]`} {
		if !bytes.Contains(got, []byte(want)) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"0.0.0.0/0", "::/0", "192.0.2.1/24", "192.0.2.1", ", ,"} {
		settings["JUMPGATE_TRUSTED_PROXIES"] = bad
		if _, err := render(get); err == nil {
			t.Errorf("accepted unsafe proxy %q", bad)
		}
	}
	settings["USE_LB"] = "1"
	for _, bad := range []string{"a:443", "443:443", "[::1]", "70000", "00", "192.0.2.1:0", "-80"} {
		settings["HTTPS_PORT"] = bad
		if _, err := render(get); err == nil {
			t.Errorf("accepted invalid address %q", bad)
		}
	}
}

func TestProtectExistingPolicyAndTCPHandover(t *testing.T) {
	t.Setenv("JUMPGATE_COMPONENT_LAYOUT", "consolidated")
	t.Setenv("JUMPGATE_TCP_STREAMS", "")
	for _, content := range []string{"", "[streams.ssh]\nbind='0.0.0.0:2222'\n", "streams = { ssh = { bind = '0.0.0.0:2222' } }\n", "invalid ["} {
		p := filepath.Join(t.TempDir(), "gateway.toml")
		if err := os.WriteFile(p+".installer-defaults", []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if content != "" {
			if err := os.WriteFile(p, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
		for _, apply := range []bool{false, true} {
			if initialize(p, apply) == nil {
				t.Fatalf("unexpected automatic migration of %q", content)
			}
			b, err := os.ReadFile(p)
			if (content == "" && !os.IsNotExist(err)) || string(b) != content {
				t.Fatal("overwrote or regenerated active policy")
			}
		}
	}
}
