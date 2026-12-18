package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"syscall"

	"github.com/pelletier/go-toml/v2"
)

const maxGatewayConfig = 256 * 1024

// Run the local password bridge with a projection. It needs no access to
// any of the route, TLS, Worker or application directories.
func consoleInput(path string) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 {
		return nil, errors.New("private regular gateway configuration required")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxGatewayConfig+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxGatewayConfig {
		return nil, errors.New("gateway configuration exceeds 256 KiB")
	}
	var cfg struct {
		Web struct {
			Bind             string `toml:"bind,omitempty"`
			Password         string `toml:"password,omitempty"`
			PasswordHash     string `toml:"password_hash,omitempty"`
			PublicOrigin     string `toml:"public_origin,omitempty"`
			PrometheusDigest string `toml:"prometheus_token_sha256,omitempty"`
			VPNStatusFile    string `toml:"vpn_status_file,omitempty"`
		} `toml:"web"`
	}
	if toml.Unmarshal(raw, &cfg) != nil || (cfg.Web.Password == "") == (cfg.Web.PasswordHash == "") || len(cfg.Web.Password) > 256 {
		return nil, errors.New("invalid or missing web settings") // Parser errors can quote credentials.
	}
	port := 1
	if cfg.Web.Bind != "" {
		addr, err := netip.ParseAddrPort(cfg.Web.Bind)
		if err != nil || addr.Port() == 0 {
			return nil, errors.New("invalid web.bind")
		}
		if addr.Port() == 1 {
			port = 2
		}
	}
	web, err := toml.Marshal(cfg)
	if err != nil {
		return nil, errors.New("cannot serialize web settings")
	}
	prefix := fmt.Sprintf("[listener]\nbind = '127.0.0.1:%d'\nwelcome_page = true\n", port)
	return append([]byte(prefix), web...), nil
}

// Inherit an unlinked 0600 file in the console's private tmpfs. Its content
// never appears in environment variables, arguments, logs or a named file.
func startConsole() error {
	data, err := consoleInput(configPath)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("/tmp", ".jumpgate-web-*")
	if err != nil {
		return err
	}
	defer f.Close()
	if err = os.Remove(f.Name()); err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	// Dup returns a descriptor without close-on-exec on Linux and macOS.
	fd, err := syscall.Dup(int(f.Fd()))
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	const binary = "/usr/local/bin/jumpgate"
	args := []string{"jumpgate", "web", "--config", fmt.Sprintf("/proc/self/fd/%d", fd), "--socket", "/run/jumpgate/control.sock", "--assets", "/usr/share/jumpgate/web", "--listen", "127.0.0.1:" + setting("JUMPGATE_CONSOLE_PORT", "39090")}
	if os.Getenv("JUMPGATE_PRIVATE_ACCESS_MONITOR") == "1" {
		if help, err := exec.Command(binary, "web", "--help").Output(); err == nil && bytes.Contains(help, []byte("--vpn-status-file")) {
			args = append(args, "--vpn-status-file", "/run/jumpwaf-vpn/status.json")
		}
	}
	return syscall.Exec(binary, args, os.Environ())
}
