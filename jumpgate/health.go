package main

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// The EE image already copies /usr/share/jumpgate from its pinned OCI stage.
// Older releases have IMAGE_TAG but no capability marker and must keep their
// byte-identical template during the independent gateway release cycle.
func bundledHealthChecks() bool {
	if _, err := os.Stat("/usr/share/jumpgate/IMAGE_TAG"); os.IsNotExist(err) {
		return true // local renderer and development builds
	}
	_, err := os.Stat("/usr/share/jumpgate/active-health-v1")
	return err == nil
}

func healthFields(id, sep string) string {
	path := map[string]string{
		"core": "/api/health/", "koko": "/koko/health/", "chen": "/ready",
		"kael": "/kael/health/ready", "razor": "/razor/health/", "nec": "/nec/health/",
		"jms-adapter": "/healthz",
	}[id]
	fields := []string{"interval_ms = 10000", "timeout_ms = 3000", "failures = 3", "successes = 2"}
	// The SSO console requires authenticated proxy headers. Only probe TCP.
	if path != "" {
		fields = append(fields, fmt.Sprintf("path = %q", path))
	}
	if id == "core" {
		fields = append(fields, `json_true = "status"`)
	}
	return strings.Join(fields, sep)
}

// Apply only the addition of health checks to a customized, known baseline.
// Never rewrite Worker source, secrets, comments or the operator's WAF rules.
// Parsing both versions also guards against a TOML-looking line in a script.
func addHealthChecks(active, previous, legacy, current []byte, sso bool) ([]byte, bool) {
	if bytes.Equal(current, legacy) {
		return nil, false
	}
	if !bytes.Equal(previous, legacy) {
		migrated, ok := migrateLegacyConsole(active, previous, legacy, sso)
		if !ok {
			return nil, false
		}
		active = migrated
	}
	var expected, defaults map[string]any
	if toml.Unmarshal(active, &expected) != nil || toml.Unmarshal(current, &defaults) != nil {
		return nil, false
	}
	pools, _ := expected["upstreams"].(map[string]any)
	managed, _ := defaults["upstreams"].(map[string]any)
	names := make([]string, 0, len(managed))
	for name := range managed {
		names = append(names, name)
	}
	sort.Strings(names)
	out := bytes.Clone(active)
	for _, name := range names {
		pool, _ := pools[name].(map[string]any)
		original, _ := managed[name].(map[string]any)
		if pool == nil || pool["health_check"] != nil || !reflect.DeepEqual(pool["endpoints"], original["endpoints"]) {
			continue
		}
		pool["health_check"] = original["health_check"]
		out = append(out, []byte("\n[upstreams."+name+".health_check]\n"+healthFields(name, "\n")+"\n")...)
	}
	var result map[string]any
	if toml.Unmarshal(out, &result) != nil || !reflect.DeepEqual(result, expected) {
		return nil, false
	}
	return out, true
}
