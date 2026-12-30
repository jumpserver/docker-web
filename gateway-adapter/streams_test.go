package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

const combinedListeners = `{
 "ssh":{"bind":"0.0.0.0:2222","protocol":"tcp","published_address":"127.0.0.1:22222","endpoints":["koko-jumpwaf:2222"],"proxy_protocol":"v1","refresh_dns":true,"proxy_protocol_receive":"auto","proxy_protocol_trusted_cidrs":["10.0.1.9/32"]},
 "branch":{"bind":"0.0.0.0:2222","protocol":"udp","display_name":"分支隧道","published_address":"127.0.0.1:22222","endpoints":["vpn-a:51820","vpn-b:51820"],"refresh_dns":true,"allow_cidrs":["10.11.0.0/16"],"max_sessions":128}
}`

func TestManagedStreamPlan(t *testing.T) {
	b, err := renderListeners(combinedListeners)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Streams map[string]listenerPlan `toml:"streams"`
	}
	if err := toml.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	tcp, udp := cfg.Streams["ssh"], cfg.Streams["branch"]
	if tcp.Receive != "auto" || tcp.Proxy != "v1" || len(tcp.Trusted) != 1 ||
		tcp.Bind != udp.Bind || tcp.Published != udp.Published ||
		udp.Protocol != "udp" || udp.Proxy != "" || len(udp.Endpoints) != 2 ||
		!udp.RefreshDNS || udp.Display != "分支隧道" || len(udp.Allow) != 1 || udp.Sessions != 128 {
		t.Fatalf("invalid listeners %s", b)
	}
	for _, v := range []string{
		"null", combinedListeners + "[]", strings.Replace(combinedListeners, `"udp"`, `"tcp"`, 1),
		strings.Replace(combinedListeners, `"udp"`, `"udp","proxy_protocol":"v1"`, 1),
		strings.Replace(combinedListeners, `"udp"`, `"udp","unknown":1`, 1),
		strings.Replace(combinedListeners, `"udp"`, `"raw"`, 1),
		strings.Replace(combinedListeners, `"0.0.0.0:2222"`, `"0.0.0.0:0"`, 1),
	} {
		if _, err := renderListeners(v); err == nil {
			t.Fatal("invalid listener plan accepted")
		}
	}
}

func TestManagedListenerHandoverAndDrift(t *testing.T) {
	t.Setenv("JUMPGATE_COMPONENT_LAYOUT", "consolidated")
	t.Setenv("JUMPGATE_TCP_STREAMS", "")
	t.Setenv("JUMPGATE_STREAMS", "")
	p := filepath.Join(t.TempDir(), "gateway.toml")
	if err := initialize(p, true); err != nil {
		t.Fatal(err)
	}
	old, _ := os.ReadFile(p)
	suffix := []byte("\n[web]\nbind = '127.0.0.1:39090'\npassword_hash = 'preserved'\n")
	if err := os.WriteFile(p, append(bytes.Clone(old), suffix...), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JUMPGATE_STREAMS", combinedListeners)
	if err := initialize(p, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, append(bytes.Clone(old), suffix...)) {
		t.Fatal("preflight wrote active policy")
	}
	if err := initialize(p, true); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	base, _ := os.ReadFile(p + ".installer-defaults")
	if !bytes.Contains(got, []byte(streamMarker)) || !bytes.Equal(got, append(bytes.Clone(base), suffix...)) {
		t.Fatal("lost console or leaked it into baseline")
	}
	for _, edit := range []struct {
		from, to string
		valid    bool
	}{
		{"vpn-a:51820", "vpn-c:51820", true},
		{"127.0.0.1:22222", "127.0.0.1:4444", false},
		{"0.0.0.0:2222", "0.0.0.0:1111", false},
		{"[streams.ssh]", "[streams.absent]", false},
		{"proxy_protocol = 'v1'", "proxy_protocol = 'off'", false},
	} {
		edited := bytes.Replace(got, []byte(edit.from), []byte(edit.to), 1)
		if bytes.Equal(edited, got) {
			t.Fatal("fixture failed to change " + edit.from)
		}
		if err := os.WriteFile(p, edited, 0600); err != nil {
			t.Fatal(err)
		}
		if err := initialize(p, true); (err == nil) != edit.valid {
			t.Fatalf("%s: %v", edit.from, err)
		}
		if b, _ := os.ReadFile(p); !bytes.Equal(edited, b) {
			t.Fatal("operator configuration was overwritten")
		}
	}
	if err := os.WriteFile(p, got, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JUMPGATE_STREAMS", "{}")
	if err := initialize(p, true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); !bytes.Equal(b, append(old, suffix...)) {
		t.Fatal("last managed listener was not removed cleanly")
	}
}
