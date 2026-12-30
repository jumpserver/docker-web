package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// The installer publishes these exact sockets in Compose. The adapter converts
// an allowlisted subset of the native stream settings, never arbitrary TOML.
type listenerPlan struct {
	Protocol   string   `json:"protocol" toml:"protocol"`
	Bind       string   `json:"bind" toml:"bind"`
	Published  string   `json:"published_address" toml:"published_address"`
	Display    string   `json:"display_name" toml:"display_name,omitempty"`
	Endpoints  []string `json:"endpoints" toml:"endpoints"`
	RefreshDNS bool     `json:"refresh_dns" toml:"refresh_dns"`
	Proxy      string   `json:"proxy_protocol" toml:"proxy_protocol,omitempty"`
	Receive    string   `json:"proxy_protocol_receive" toml:"proxy_protocol_receive,omitempty"`
	Trusted    []string `json:"proxy_protocol_trusted_cidrs" toml:"proxy_protocol_trusted_cidrs,omitempty"`
	Allow      []string `json:"allow_cidrs" toml:"allow_cidrs,omitempty"`
	Deny       []string `json:"deny_cidrs" toml:"deny_cidrs,omitempty"`
	Idle       uint64   `json:"idle_timeout_ms" toml:"idle_timeout_ms,omitempty"`
	Sessions   uint32   `json:"max_sessions" toml:"max_sessions,omitempty"`
}

const streamMarker = "\n# Installer-managed stream publications\n"

func renderListeners(plan string) ([]byte, error) {
	var listeners map[string]listenerPlan
	decoder := json.NewDecoder(strings.NewReader(plan))
	decoder.DisallowUnknownFields()
	if len(plan) > 65536 || !json.Valid([]byte(plan)) || decoder.Decode(&listeners) != nil || listeners == nil || len(listeners) > 64 {
		return nil, errors.New("invalid JUMPGATE_STREAMS port plan")
	}
	if len(listeners) == 0 {
		return nil, nil
	}
	type socket struct {
		protocol string
		port     uint16
	}
	sockets := make(map[socket]bool)
	for name, s := range listeners {
		addr, err := netip.ParseAddrPort(s.Bind)
		external, extErr := netip.ParseAddrPort(s.Published)
		if name == "" || len(s.Endpoints) == 0 || len(s.Endpoints) > 64 || err != nil || addr.Port() == 0 || !addr.Addr().IsUnspecified() ||
			extErr != nil || external.Port() == 0 || (s.Protocol != "tcp" && s.Protocol != "udp") {
			return nil, fmt.Errorf("invalid %q stream socket or endpoints", name)
		}
		if s.Protocol == "udp" && (s.Proxy != "" || s.Receive != "" || len(s.Trusted) != 0) {
			return nil, fmt.Errorf("UDP stream %q cannot carry PROXY protocol", name)
		}
		k := socket{s.Protocol, addr.Port()}
		if sockets[k] {
			return nil, fmt.Errorf("duplicate stream socket %s/%d", k.protocol, k.port)
		}
		sockets[k] = true
	}
	config, err := toml.Marshal(struct {
		Streams map[string]listenerPlan `toml:"streams"`
	}{listeners})
	if err != nil {
		return nil, err
	}
	return append([]byte(streamMarker), config...), nil
}

// Limits, ACLs and balancing remain operator-editable. Do not publish a socket
// with a missing listener, wrong protocol, or a missing backend PROXY header.
func checkManagedListeners(active, defaults []byte) error {
	if !bytes.Contains(defaults, []byte(streamMarker)) {
		return nil
	}
	type config struct {
		Streams map[string]listenerPlan `toml:"streams"`
	}
	var expected, actual config
	if toml.Unmarshal(defaults, &expected) != nil || toml.Unmarshal(active, &actual) != nil {
		return errors.New("cannot validate the published stream listeners")
	}
	for name, want := range expected.Streams {
		got, ok := actual.Streams[name]
		if !ok || got.Protocol != want.Protocol || got.Bind != want.Bind || got.Published != want.Published ||
			(want.Proxy != "" && want.Proxy != got.Proxy) {
			return fmt.Errorf("stream %q no longer matches its installer publication; review gateway render before restarting", name)
		}
	}
	return nil
}
