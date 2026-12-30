package main

import (
	"bytes"
	"reflect"

	"github.com/pelletier/go-toml/v2"
)

// Browser forms from the previous Lina release use a POST. Never put their
// ticket in the URL. The relative redirect cannot change the origin.
func legacyConsoleRoute(enabled bool) string {
	const mount = "\n[[routes]]\nid = \"gateway-console-legacy\"\nhost = \"*\"\npath_prefix = \"/jumpwaf\"\n"
	if enabled {
		return mount + "redirect = { location = \"/jumpgate\", status = 307, append_suffix = true, preserve_query = true }\n"
	}
	return mount + "response = { status = 404, content_type = \"text/plain\", body = \"\" }\n"
}

// Only the installer-generated fields may change here. The existing TLS and
// log paths remain valid through the image aliases. User routes, rules and
// scripts are kept byte-for-byte. Unknown edits require an explicit merge.
func migrateLegacyConsole(active, previous, current []byte, enabled bool) ([]byte, bool) {
	alias := []byte(legacyConsoleRoute(enabled))
	before := bytes.Replace(current, alias, nil, 1)
	before = bytes.ReplaceAll(before, []byte("/var/lib/jumpgate/tls/"), []byte("/var/lib/jumpwaf/tls/"))
	before = bytes.ReplaceAll(before, []byte("/var/log/jumpgate/"), []byte("/var/log/jumpwaf/"))
	before = bytes.Replace(before, []byte(`path_prefix = "/jumpgate"`), []byte(`path_prefix = "/jumpwaf"`), 1)
	if !bytes.Equal(previous, before) {
		return nil, false
	}
	// Resume after an interruption between the two atomic writes.
	if bytes.HasSuffix(active, alias) {
		return active, true
	}
	id := "gateway-console"
	if !enabled {
		id += "-disabled"
	}
	var tree struct {
		Routes []struct {
			ID     string `toml:"id"`
			Prefix string `toml:"path_prefix"`
		} `toml:"routes"`
	}
	if toml.Unmarshal(active, &tree) != nil {
		return nil, false
	}
	found := false
	for _, r := range tree.Routes {
		if r.Prefix == "/jumpgate" || r.ID == "gateway-console-legacy" {
			return nil, false
		}
		if r.ID == id && r.Prefix == "/jumpwaf" {
			found = true
		}
	}
	if !found {
		return nil, false
	}
	for _, q := range []string{`"`, "'"} {
		needle := []byte("\npath_prefix = " + q + "/jumpwaf" + q + "\n")
		if bytes.Count(active, needle) != 1 {
			continue
		}
		out := bytes.Replace(active, needle, bytes.Replace(needle, []byte("/jumpwaf"), []byte("/jumpgate"), 1), 1)
		// A Worker can itself contain TOML-looking text. Confirm the replacement
		// modified only the intended parsed field before accepting it.
		var oldDoc, newDoc map[string]any
		if toml.Unmarshal(active, &oldDoc) != nil || toml.Unmarshal(out, &newDoc) != nil {
			return nil, false
		}
		routes, _ := oldDoc["routes"].([]any)
		for _, entry := range routes {
			item, _ := entry.(map[string]any)
			if item["id"] == id {
				item["path_prefix"] = "/jumpgate"
			}
		}
		if !reflect.DeepEqual(oldDoc, newDoc) {
			return nil, false
		}
		return append(out, alias...), true
	}
	return nil, false
}
