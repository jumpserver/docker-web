package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func initializeConsole(handoff *os.File) error {
	if err := initializeWithCheck(configPath, true, validateGateway); err != nil {
		return err
	}
	return prepareConsole(configPath, "/usr/local/bin/jumpgate", setting("JUMPGATE_CONSOLE_PORT", "39090"), handoff)
}

// Only the root startup process can open the host handoff. Pass a write-only
// descriptor to the short-lived initializer; the network processes never get it.
func bootstrapInstalledConsole() error {
	const directory = "/run/jumpgate-bootstrap"
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return fmt.Errorf("initial password directory must be root-owned and mode 0700")
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	path := filepath.Join(directory, "initial-password")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return err
	}
	st := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || st.Uid != 0 || st.Nlink != 1 {
		return fmt.Errorf("initial password handoff must be a private root-owned regular file")
	}
	if err := dir.Sync(); err != nil {
		return err
	}
	cmd := exec.Command("/usr/bin/setpriv", "--reuid=65534", "--regid=65534", "--clear-groups", "--no-new-privs", "/usr/local/bin/jumpgate-jms", "initialize-console")
	cmd.ExtraFiles = []*os.File{file}
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	// An existing credential (including a migrated password) produces no handoff.
	if fi, statErr := file.Stat(); statErr == nil && fi.Size() == 0 {
		if unlinkErr := os.Remove(path); err == nil {
			err = unlinkErr
		}
	}
	return err
}

// The private Web settings follow the installer template. Keep the entire
// section verbatim across template updates, including an operator's bind and
// password. Never copy it to installer-defaults or installer-candidate.
func consoleSuffix(active, template []byte) []byte {
	suffix, ok := bytes.CutPrefix(active, template)
	if !ok || len(template) == 0 {
		return nil
	}
	lines := bytes.Split(bytes.TrimSpace(suffix), []byte("\n"))
	if !bytes.Equal(bytes.TrimSpace(lines[0]), []byte("[web]")) {
		return nil
	}
	for _, line := range lines[1:] {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		key, _, ok := bytes.Cut(line, []byte("="))
		if !ok {
			return nil // Other operator edits follow the regular explicit merge process.
		}
		switch string(bytes.TrimSpace(key)) {
		case "password", "password_hash", "bind", "public_origin", "prometheus_token_sha256", "vpn_status_file":
		default:
			return nil
		}
	}
	return suffix
}

func prepareConsole(path, binary, port string, handoff *os.File) error {
	help, _ := exec.Command(binary, "web", "--help").CombinedOutput()
	if !bytes.Contains(help, []byte("init-password")) {
		return nil // The bundled legacy bridge does not support [web].
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return fmt.Errorf("console configuration must be a regular file with one link")
	}
	original, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// The Rust initializer understands the full TOML grammar. Prepare a
	// private copy so a new password and the previous installer port are
	// published together. An existing [web] table belongs to the operator.
	file, err := os.CreateTemp(filepath.Dir(path), ".console-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err = file.Close(); err != nil {
		return err
	}
	// Give the TOML editor an explicitly positioned table. Otherwise it
	// may insert a new table between installer-owned array elements.
	var generated []byte
	init := func(source []byte) ([]byte, error) {
		if err := os.WriteFile(file.Name(), source, 0600); err != nil {
			return nil, err
		}
		cmd := exec.Command(binary, "web", "init-password", "--config", file.Name())
		output, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("initialize console password: %w", err)
		}
		generated = bytes.TrimSpace(output)
		return os.ReadFile(file.Name())
	}
	section := append(bytes.Clone(original), "\n[web]\n"...)
	seeded := append(bytes.Clone(section), fmt.Sprintf("bind = %q\n", "127.0.0.1:"+port)...)
	initialized, seedErr := init(seeded)
	if seedErr != nil {
		// A valid original and an invalid empty extension establish that
		// the operator already has a Web table. This includes inline TOML.
		// A valid extension means the requested port itself was rejected.
		initialized, err = init(original)
		if err != nil {
			return err
		}
		if _, err := init(section); err == nil {
			return fmt.Errorf("invalid JUMPGATE_CONSOLE_PORT: %w", seedErr)
		}
	}
	if bytes.Equal(original, initialized) && info.Mode().Perm() == 0600 {
		return nil
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(current, info) || info.Size() != current.Size() || !info.ModTime().Equal(current.ModTime()) || current.Sys().(*syscall.Stat_t).Nlink != 1 {
		return fmt.Errorf("configuration changed while initializing the console; retry")
	}
	// The native verifier initializer prints a fresh credential once. Commit
	// its private handoff before publishing the corresponding verifier.
	if len(generated) != 0 {
		if len(generated) != 64 {
			return fmt.Errorf("unexpected console initializer output")
		}
		if _, err := hex.DecodeString(string(generated)); err != nil {
			return fmt.Errorf("unexpected console initializer output")
		}
		password := append(generated, '\n')
		if handoff == nil {
			if os.Getenv("JUMPGATE_COMPAT_PORTS") == "1" {
				return fmt.Errorf("packaged gateway requires root startup for initial password delivery")
			}
			// Standalone non-root adapter runs use their private config directory.
			if err := atomic(filepath.Join(filepath.Dir(path), "initial-password"), password); err != nil {
				return err
			}
		} else {
			if _, err := handoff.WriteAt(password, 0); err != nil {
				return err
			}
			if err := handoff.Truncate(int64(len(password))); err != nil {
				return err
			}
			if err := handoff.Sync(); err != nil {
				return err
			}
		}
	}
	return atomic(path, initialized)
}
