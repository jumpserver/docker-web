package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// The console stays in the jms_web network namespace. Only Core gets the
// separate issuer socket. No password is accepted on the public subpath.
const (
	adapterAddress = "127.0.0.1:51980"
	consoleAddress = "127.0.0.1:39090"
	issuerSocket   = "/run/jumpwaf-sso/issue.sock"
	consoleMeta    = `<meta name="jumpgate-sso-login" data-mount="/jumpgate/" data-session-check="true" content="/ui/#/settings/jumpgate">`
)

func checkOrigin(value string) error {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" ||
		value != "https://"+strings.ToLower(u.Host) || strings.ContainsAny(u.Host, "%\\") ||
		strings.HasSuffix(u.Host, ":") {
		return errors.New("JUMPGATE_SSO_ORIGIN must be a canonical HTTPS origin without a path")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 || n == 443 || port[0] == '0' {
			return errors.New("omit the default HTTPS port and use an explicit valid non-default port")
		}
	}
	return nil
}

func stageConsole(path string) error {
	html, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if bytes.Count(html, []byte("</head>")) != 1 || bytes.Contains(html, []byte("jumpgate-sso-login")) || bytes.Contains(html, []byte("jumpwaf-sso-login")) {
		return errors.New("unexpected console index")
	}
	return os.WriteFile(path, bytes.Replace(html, []byte("</head>"), []byte(consoleMeta+"</head>"), 1), 0644)
}

func ssoConfig(origin string) []byte {
	return []byte(fmt.Sprintf("[listener]\nbind = '127.0.0.1:1'\nwelcome_page = true\n"+
		"[web]\nbind = %q\npublic_origin = %q\n", consoleAddress, origin))
}

// Parse both configuration files with the bundled daemon, including the
// static directory grants and certificate/key pair, before activation.
func validateGateway(data []byte) error {
	check := func(data []byte) error {
		path, err := writeCandidate(configPath, data)
		if err != nil {
			return err
		}
		defer os.Remove(path)
		_, err = subprocess("/usr/local/bin/jumpgate", []string{"check", path}, nil)
		if err != nil {
			return fmt.Errorf("gateway configuration rejected: %w", err)
		}
		return nil
	}
	if origin := os.Getenv("JUMPGATE_SSO_ORIGIN"); origin != "" {
		if err := check(ssoConfig(origin)); err != nil {
			return err
		}
	}
	return check(data)
}

func splitSource(data []byte) bool {
	var source struct {
		Includes []string `toml:"includes"`
	}
	return toml.Unmarshal(data, &source) == nil && source.Includes != nil
}

// Relative includes must be checked beside the entry point, under the same
// unprivileged identity. Standalone SSO projections still use private tmpfs.
func writeCandidate(entry string, data []byte) (string, error) {
	if splitSource(data) {
		return writeIn(filepath.Dir(entry), data)
	}
	return writeTemporary(data)
}

func writeTemporary(data []byte) (string, error) {
	return writeIn("/tmp", data)
}

func writeIn(dir string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, ".gateway-*.toml")
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	err = errors.Join(err, f.Close())
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// A transient management outage must not tear down business connections.
func superviseConsole(ctx context.Context, origin string) {
	for ctx.Err() == nil {
		err := runConsole(ctx, origin)
		if ctx.Err() != nil {
			return
		}
		log.Printf("console stopped (%v), retrying in 5s", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func runConsole(ctx context.Context, origin string) error {
	path, err := writeTemporary(ssoConfig(origin))
	if err != nil {
		return err
	}
	defer os.Remove(path)
	args := []string{"web", "--config", path, "--socket", "/run/jumpgate/control.sock",
		"--assets", "/usr/share/jumpgate/web", "--sso-socket", issuerSocket, "--sso-check", adapterAddress}
	if os.Getenv("JUMPGATE_PRIVATE_ACCESS_MONITOR") == "1" {
		args = append(args, "--vpn-status-file", "/run/jumpwaf-vpn/status.json")
	}
	cmd := exec.CommandContext(ctx, "/usr/local/bin/jumpgate", args...)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
