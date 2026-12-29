package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

func bodyLimit(v string) (uint64, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		v = "4096m"
	}
	factor := uint64(1)
	for _, s := range []struct {
		unit   string
		factor uint64
	}{{"k", 1024}, {"m", 1 << 20}, {"g", 1 << 30}} {
		if strings.HasSuffix(v, s.unit) {
			v = strings.TrimSuffix(v, s.unit)
			factor = s.factor
			break
		}
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil || n > ^uint64(0)/factor {
		return 0, errors.New("invalid CLIENT_MAX_BODY_SIZE")
	}
	return n * factor, nil
}

// Omitted installer values inherit the daemon defaults and preserve existing TOML.
func accessLogLimits(get func(string) string, b *bytes.Buffer) error {
	for _, limit := range []struct {
		env, field      string
		min, max, scale uint64
	}{
		{"JUMPGATE_LOG_MAX_SIZE_MIB", "max_size_bytes", 1, 1 << 20, 1 << 20},
		{"JUMPGATE_LOG_ROTATE_SECONDS", "rotate_interval_seconds", 1, 31536000, 1},
		{"JUMPGATE_LOG_RETENTION_DAYS", "retention_days", 1, 3650, 1},
		{"JUMPGATE_LOG_MAX_TOTAL_MIB", "max_total_bytes", 1, 1 << 24, 1 << 20},
		{"JUMPGATE_LOG_MAX_TOTAL_FILES", "max_total_files", 2, 1000000, 1},
	} {
		if value := get(limit.env); value != "" {
			n, err := strconv.ParseUint(value, 10, 64)
			if err != nil || n < limit.min || n > limit.max {
				return fmt.Errorf("%s must be an integer between %d and %d", limit.env, limit.min, limit.max)
			}
			fmt.Fprintf(b, "%s = %d\n", limit.field, n*limit.scale)
		}
	}
	return nil
}
func setting(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// Compose may publish a numeric port or an address-specific host binding.
// Redirects use only its port. Never turn a loopback binding into a wildcard.
func publishedPort(value, defHost string) (string, uint64, error) {
	if value == "" || value == "0" {
		return "", 0, nil
	}
	host, port := strings.Trim(defHost, "[]"), value
	if strings.Contains(value, ":") {
		var err error
		host, port, err = net.SplitHostPort(value)
		if err != nil || net.ParseIP(host) == nil {
			return "", 0, errors.New("expected a port or IP:port")
		}
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != port {
		return "", 0, errors.New("expected a valid port number")
	}
	return net.JoinHostPort(host, port), n, nil
}

func render(get func(string) string) ([]byte, error) {
	return renderTemplate(get, bundledHealthChecks())
}

func renderTemplate(get func(string) string, probes bool) ([]byte, error) {
	var b bytes.Buffer
	write := func(format string, v ...any) { fmt.Fprintf(&b, format, v...) }
	lan := "0.0.0.0"
	if get("USE_IPV6") == "1" {
		lan = "[::]"
	}
	httpPort, httpsPort := ":8080", ":8443"
	packaged := get("JUMPGATE_COMPAT_PORTS") == "1"
	if packaged {
		httpPort, httpsPort = ":80", ":443"
	}
	write("[listener]\nbind = %q\ngzip = %t\n", lan+httpPort, get("GZIP") != "off")
	if get("BROTLI") == "on" {
		write("brotli = true\n")
	}
	var n uint64
	for _, binding := range []struct{ key, field string }{
		{"HTTP_PORT", "published_address"},
		{"HTTPS_PORT", "https_published_address"},
	} {
		value, port, err := publishedPort(get(binding.key), lan)
		if err != nil {
			return nil, fmt.Errorf("invalid %s: %w", binding.key, err)
		}
		if binding.key == "HTTPS_PORT" {
			n = port
		}
		if override := get("JUMPGATE_PUBLISHED_" + binding.key); override != "" {
			value = override
		} else if !packaged {
			continue
		}
		if value != "" {
			write("%s = %q\n", binding.field, value)
		}
	}
	if n != 0 {
		write("https_bind = %q\nredirect_http_to_https_port = %d\ntls_cert = \"/var/lib/jumpgate/tls/server.crt\"\ntls_key = \"/var/lib/jumpgate/tls/server.key\"\n", lan+httpsPort, n)
	}
	if raw := get("JUMPGATE_TRUSTED_PROXIES"); get("USE_LB") == "0" && strings.TrimSpace(raw) != "" {
		ips := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
		var list []string
		for _, cidr := range ips {
			ip, network, e := net.ParseCIDR(cidr)
			if e != nil || !ip.Equal(network.IP) {
				return nil, errors.New("invalid JUMPGATE_TRUSTED_PROXIES CIDR")
			}
			if bits, _ := network.Mask.Size(); bits == 0 {
				return nil, errors.New("JUMPGATE_TRUSTED_PROXIES cannot trust every peer")
			}
			list = append(list, strconv.Quote(cidr))
		}
		if len(list) == 0 {
			return nil, errors.New("empty JUMPGATE_TRUSTED_PROXIES")
		}
		write("\n[forwarding]\ntrusted_proxies = [%s]\n", strings.Join(list, ", "))
	}
	max, err := bodyLimit(get("CLIENT_MAX_BODY_SIZE"))
	if err != nil {
		return nil, err
	}
	consolidated := get("JUMPGATE_COMPONENT_LAYOUT") == "consolidated"
	// JDMC's Web log browser and backup read the dedicated installer volume.
	write("\n[access_log]\nenabled = true\n")
	if packaged {
		write("output = \"file\"\npath = \"/var/log/jumpgate/access.log\"\n")
		if err := accessLogLimits(get, &b); err != nil {
			return nil, err
		}
	} else {
		write("output = \"stderr\"\n")
	}
	pool := func(id, url string, discover bool) {
		write("\n[upstreams.%s]\nendpoints = [%q]\nrefresh_dns = %t\nconnect_timeout_ms = 30000\nidle_timeout_ms = 600000\n", id, url, discover)
		if probes {
			write("health_check = { %s }\n", healthFields(id, ", "))
		}
	}
	labels := map[string]string{
		"web-portal": "JumpServer 门户", "lina": "Lina 管理门户", "luna": "Luna 终端工作台",
		"player": "会话播放器", "public-static": "公共静态资源", "acme-challenge": "域名与证书验证",
		"wecom-verification": "企业微信域名验证", "downloads": "客户端下载", "web-health": "网关健康检查",
		"robots": "爬虫访问规则", "private-media": "私有媒体目录",
	}
	route := func(id, prefix string) {
		write("\n[[routes]]\nid = %q\nhost = \"*\"\npath_prefix = %q\n", id, prefix)
		if label := labels[id]; label != "" {
			write("display_name = %q\n", label)
		}
	}
	policy := func() {
		if max > 0 {
			write("[routes.policy]\nmax_body_bytes = %d\n", max)
		}
	}
	proxy := func(id, prefix, upstream string) {
		route(id, prefix)
		write("upstream = %q\n", upstream)
		policy()
	}
	static := func(id, prefix, root string, spa bool, fallback string) {
		route(id, prefix)
		write("[routes.static_files]\nroot = %q\n", root)
		if spa {
			write("spa = true\nprecompressed = %t\n", get("GZIP") != "off")
		}
		if fallback != "" {
			write("fallback_redirect = %q\n", fallback)
		}
		policy()
	}
	response := func(id, prefix string, exact bool, status int, contentType, body string) {
		route(id, prefix)
		if exact {
			write("exact_path = true\n")
		}
		if status == 200 {
			write("allow_methods = [\"GET\", \"HEAD\"]\n")
		}
		write("[routes.response]\nstatus = %d\ncontent_type = %q\nbody = %q\n", status, contentType, body)
		policy()
	}

	static("web-portal", "/", "/opt/lina", true, "")
	static("lina", "/ui", "/opt/lina", true, "")
	static("luna", "/luna", "/opt/luna", true, "")
	static("player", "/player", "/opt/player", true, "")
	static("public-static", "/static", "/opt/jumpserver/data/static", false, "")
	static("acme-challenge", "/.well-known", "/opt/jumpserver/data/.well-known", false, "")
	route("wecom-verification", "/")
	write("filename_pattern = \"WW_verify_*.txt\"\n[routes.static_files]\nroot = \"/opt/jumpserver/data\"\n")
	policy()
	static("downloads", "/download", "/opt/download", false, "https://static.jumpserver.org/download/")
	response("web-health", "/web/health", false, 200, "application/json", `{"status": "ok"}`)
	response("robots", "/robots.txt", true, 200, "text/plain; charset=utf-8", "User-agent: *\nDisallow: /\n")
	response("private-media", "/private-media", false, 404, "text/plain", "")
	if get("CORE_ENABLED") != "0" || get("USE_XPACK") == "1" {
		pool("jms-adapter", "http://127.0.0.1:51980", false)
	}
	if get("CORE_ENABLED") != "0" {
		pool("core", "http://core:8080", true)
		if consolidated {
			route("oauth-authorization-server", "/.well-known/oauth-authorization-server")
			write("exact_path = true\nupstream = \"core\"\n")
			policy()
		}
		for _, s := range []string{"core", "api", "ws"} {
			proxy("core-"+s, "/"+s, "core")
		}
		// These Django routes can authorize a private file using X-Accel-Redirect.
		for _, s := range []struct{ id, prefix string }{{"protected-media", "/media"}, {"session-files", "/api/v1/terminal/sessions"}, {"ticket-files", "/api/v1/tickets"}} {
			proxy(s.id, s.prefix, "jms-adapter")
		}
	}
	for _, c := range []struct{ name, port string }{{"koko", "5000"}, {"chen", "8082"}, {"kael", "8083"}, {"razor", "8084"}} {
		if get(strings.ToUpper(c.name)+"_ENABLED") == "0" || (c.name == "razor" && get("USE_XPACK") != "1") {
			continue
		}
		host := c.name
		if consolidated {
			// In 5.3 the workbench is served under /koko, and Kael shares KoKo's container.
			if c.name == "chen" || (c.name == "kael" && get("KOKO_ENABLED") == "0") {
				continue
			}
			if c.name == "kael" {
				host = "koko"
			}
		}
		pool(c.name, "http://"+host+":"+c.port, true)
		proxy(c.name, "/"+c.name, c.name)
		if c.name == "razor" {
			// NEC runs in the Razor container in every layout.
			pool("nec", "http://"+host+":8085", true)
			proxy("nec", "/nec", "nec")
		}
	}
	if get("USE_XPACK") == "1" {
		proxy("jdmc", "/jdmc", "jms-adapter")
	}
	if origin := get("JUMPGATE_SSO_ORIGIN"); origin != "" {
		if err := checkOrigin(origin); err != nil {
			return nil, err
		}
		if get("CORE_ENABLED") == "0" || get("USE_XPACK") != "1" {
			return nil, errors.New("console SSO requires a local enterprise Core")
		}
		pool("console", "http://"+consoleAddress, false)
		route("gateway-console", "/jumpgate")
		write("upstream = \"console\"\nstrip_prefix = true\n")
	} else {
		response("gateway-console-disabled", "/jumpgate", false, 404, "text/plain", "")
	}
	write("%s", legacyConsoleRoute(get("JUMPGATE_SSO_ORIGIN") != ""))
	if plan := get("JUMPGATE_STREAMS"); plan != "" {
		if get("JUMPGATE_TCP_STREAMS") != "" {
			return nil, errors.New("conflicting gateway stream plans")
		}
		listeners, err := renderListeners(plan)
		if err != nil {
			return nil, err
		}
		b.Write(listeners)
		return b.Bytes(), nil
	}
	// Compatibility with older, TCP-only installers.
	if plan := get("JUMPGATE_TCP_STREAMS"); plan != "" {
		var streams []struct {
			Name          string   `json:"name"`
			Label         string   `json:"display_name"`
			Port          uint16   `json:"port"`
			Service       string   `json:"service"`
			UpstreamHost  string   `json:"upstream_host"`
			TrustedCIDRs  []string `json:"proxy_protocol_trusted_cidrs"`
			Published     string   `json:"published_address"`
			ProxyProtocol string   `json:"proxy_protocol"`
		}
		if err := json.Unmarshal([]byte(plan), &streams); err != nil {
			return nil, fmt.Errorf("invalid JumpGate TCP port plan: %w", err)
		}
		for _, s := range streams {
			if s.Name == "" || s.Service == "" || s.Port == 0 {
				return nil, errors.New("incomplete JumpGate TCP port plan")
			}
			write("\n[streams.%q]\nprotocol = \"tcp\"\ndisplay_name = %q\n", s.Name, s.Label)
			host := s.UpstreamHost
			if host == "" {
				host = s.Service
			}
			write("bind = %q\nendpoints = [%q]\nrefresh_dns = true\nidle_timeout_ms = 86400000\n",
				fmt.Sprintf("%s:%d", lan, s.Port), net.JoinHostPort(host, strconv.Itoa(int(s.Port))))
			if len(s.TrustedCIDRs) > 0 {
				quoted := make([]string, 0, len(s.TrustedCIDRs))
				for _, cidr := range s.TrustedCIDRs {
					if _, _, err := net.ParseCIDR(cidr); err != nil {
						return nil, fmt.Errorf("invalid trusted TCP proxy CIDR: %w", err)
					}
					quoted = append(quoted, strconv.Quote(cidr))
				}
				write("proxy_protocol_trusted_cidrs = [%s]\n", strings.Join(quoted, ", "))
			}
			if s.Published != "" {
				write("published_address = %q\n", s.Published)
			}
			// Older v5.2.1 port plans did not include the outgoing protocol.
			protocol := s.ProxyProtocol
			if protocol == "" && s.Name == "koko-ssh" {
				protocol = "v1"
			}
			switch protocol {
			case "v1":
				write("proxy_protocol = \"v1\"\n")
			case "", "off":
			default:
				return nil, fmt.Errorf("unsupported outgoing PROXY protocol %q in TCP port plan", protocol)
			}
		}
	}
	return b.Bytes(), nil
}
func atomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".gateway-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// The gateway takes over Docker host bindings during this migration. Adopting
// an untracked old config with no corresponding stream listeners would drop
// published connections when the backend containers release those ports.
func initialize(path string, apply bool) error {
	return initializeWithCheck(path, apply, nil)
}

// Validate the effective configuration before writing either the active file or its baseline.
func initializeWithCheck(path string, apply bool, validate func([]byte) error) error {
	b, err := render(os.Getenv)
	if err != nil {
		return err
	}
	old, pErr := os.ReadFile(path)
	prev, sErr := os.ReadFile(path + ".installer-defaults")
	if pErr != nil && !errors.Is(pErr, os.ErrNotExist) {
		return pErr
	}
	if sErr != nil && !errors.Is(sErr, os.ErrNotExist) {
		return sErr
	}
	// Do not silently regenerate a missing active policy or claim an unknown
	// configuration as our own. A first install creates both files together.
	if errors.Is(pErr, os.ErrNotExist) && sErr == nil {
		return errors.New("active gateway.toml is missing; restore the policy from backup")
	}
	if os.Getenv("JUMPGATE_COMPONENT_LAYOUT") == "consolidated" && pErr == nil && !bytes.Contains(b, []byte("[streams.")) {
		// A previous TCP pilot may own the ports that the consolidated
		// components publish. Look at the TOML structure, including inline
		// tables, so that an automatic upgrade cannot silently drop them.
		var active struct {
			Streams map[string]any `toml:"streams"`
		}
		if toml.Unmarshal(old, &active) != nil {
			return errors.New("invalid existing gateway.toml; repair the configuration before migration")
		}
		if len(active.Streams) != 0 && !(os.Getenv("JUMPGATE_STREAMS") != "" && bytes.Contains(prev, []byte(streamMarker))) {
			return errors.New("existing stream listeners require a manual TCP port handover before migration")
		}
	}
	// A renamed installer baseline may coexist with an operator-owned policy.
	// Only migrate the exact old generated mount. Never reserialize the rest.
	if sErr == nil && !bytes.Equal(b, prev) && !bytes.Equal(old, prev) && consoleSuffix(old, prev) == nil {
		sso := os.Getenv("JUMPGATE_SSO_ORIGIN") != ""
		migrated, ok := migrateLegacyConsole(old, prev, b, sso)
		if !ok && bundledHealthChecks() {
			legacy, err := renderTemplate(os.Getenv, false)
			if err != nil {
				return err
			}
			migrated, ok = addHealthChecks(old, prev, legacy, b, sso)
		}
		if ok {
			if err := checkManagedListeners(migrated, b); err != nil {
				return err
			}
			if validate != nil {
				if err := validate(migrated); err != nil {
					return err
				}
			}
			if !apply {
				return nil
			}
			if !bytes.Equal(old, migrated) {
				if err := atomic(path, migrated); err != nil {
					return err
				}
			}
			return atomic(path+".installer-defaults", b)
		}
	}
	replaceActive := false
	var keepConsole []byte
	switch {
	case errors.Is(pErr, os.ErrNotExist):
		replaceActive = true
	case bytes.Equal(old, b) || consoleSuffix(old, b) != nil: // Repair an interrupted or initial defaults write.
	case sErr == nil && bytes.Equal(b, prev):
		if err := checkManagedListeners(old, b); err != nil {
			return err
		}
		if validate != nil {
			return validate(old)
		}
		return nil
	case sErr == nil && bytes.Equal(old, prev):
		replaceActive = true
	case consoleSuffix(old, prev) != nil:
		replaceActive = true
		keepConsole = consoleSuffix(old, prev)
	default:
		if err = atomic(path+".installer-candidate", b); err != nil {
			return err
		}
		return fmt.Errorf("installer defaults and managed gateway configuration differ; merge %s.installer-candidate before switching gateways", path)
	}
	effective := old
	if replaceActive {
		effective = append(bytes.Clone(b), keepConsole...)
	}
	if validate != nil {
		if err := validate(effective); err != nil {
			return err
		}
	}
	if !apply {
		return nil
	}
	if replaceActive {
		if err := atomic(path, effective); err != nil {
			return err
		}
	}
	return atomic(path+".installer-defaults", b)
}
