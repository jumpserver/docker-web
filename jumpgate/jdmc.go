// Maps JDMC's two legacy control commands to the live JumpGate control plane.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	serviceID  = 65534
	siteTLS    = "/var/lib/jumpgate/tls"
	controlTLS = "/run/jdmc-site/managed"
	siteCerts  = "/run/jdmc-site/cert"
	configPath = "/etc/jumpgate/config/gateway.toml"
)

// A docker exec issued by JDMC uses the container's configured user. The
// long-running origin, daemon and every native control command instead run
// permanently as the unprivileged gateway identity.
func unprivileged(args []string) error {
	return syscall.Exec("/usr/bin/setpriv", append([]string{"setpriv", "--reuid=65534", "--regid=65534", "--clear-groups", "--no-new-privs", "/usr/local/bin/jumpgate-jms"}, args...), os.Environ())
}

func subprocess(program string, args []string, input []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	if os.Geteuid() == 0 {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: serviceID, Gid: serviceID, Groups: []uint32{}}}
	}
	cmd.Stdin = bytes.NewReader(input)
	// The config can contain Worker code. Only relay native error diagnostics.
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

func ctl(input []byte, args ...string) ([]byte, error) {
	return subprocess("/usr/local/bin/jumpgate", append([]string{"ctl", "--socket", "/run/jumpgate/control.sock"}, args...), input)
}

func siteFile(root *os.Root, name string) ([]byte, error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) != name || name == "." || strings.ContainsAny(name, "\x00\r\n") {
		return nil, errors.New("invalid configured JDMC site certificate filename")
	}
	// ACME can replace the target of a relative link on each renewal.
	// Open inside the mounted root and check the very descriptor we read.
	// O_NONBLOCK prevents a FIFO from hanging a JDMC reload.
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if info, statErr := root.Lstat(name); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
				return nil, errors.New("broken JDMC site certificate link")
			}
		}
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular site certificate file")
	}
	const limit = 256 * 1024
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if len(data) > limit {
		return nil, errors.New("site certificate file exceeds size limit")
	}
	return data, err
}

func sourcePair() (cert, key []byte, err error) {
	root, err := os.OpenRoot(siteCerts)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	cert, cerr := siteFile(root, setting("SSL_CERTIFICATE", "server.crt"))
	key, kerr := siteFile(root, setting("SSL_CERTIFICATE_KEY", "server.key"))
	if errors.Is(cerr, os.ErrNotExist) && errors.Is(kerr, os.ErrNotExist) {
		// An HTTP-only installation can reserve HTTPS for later.
		if setting("HTTPS_PORT", "0") == "0" {
			return nil, nil, nil
		}
		// A fresh installer may have no source files and an instance-specific
		// managed self-signed certificate. Accept only that verified case.
		a, e1 := os.Readlink(controlTLS + "/selfsigned")
		b, e2 := os.Readlink(controlTLS + "/current")
		if e1 == nil && e2 == nil && a == b && validGeneration.MatchString(a) {
			return nil, nil, nil
		}
	}
	if cerr != nil {
		return nil, nil, cerr
	}
	if kerr != nil {
		return nil, nil, kerr
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return nil, nil, errors.New("invalid JDMC site certificate or private key")
	}
	// The legacy package ships a public example private key. The installer
	// substitutes an instance-specific certificate for that exact identity.
	if fmt.Sprintf("%x", sha256.Sum256(pair.Certificate[0])) == "57ade7a26129bef6dd57cb03a00e4a767469b8bded3cae148e163d71676f9d09" {
		return nil, nil, nil
	}
	return cert, key, nil
}

var validGeneration = regexp.MustCompile("^[0-9a-f]{64}$")

// The generation format and "current" pointer are shared with jumpgate-prepare.py.
func stagePair(dir string, cert, key []byte) (string, error) {
	return stageFiles(dir, []string{"server.crt", "server.key"}, [][]byte{cert, key})
}

func stageFiles(dir string, names []string, data [][]byte) (string, error) {
	if len(names) != len(data) || len(names) == 0 {
		return "", errors.New("invalid certificate generation")
	}
	h := sha256.New()
	for i, part := range data {
		if i > 0 {
			h.Write([]byte{0})
		}
		h.Write(part)
	}
	id := fmt.Sprintf("%x", h.Sum(nil))
	target := filepath.Join(dir, id)
	if info, err := os.Lstat(target); err == nil {
		if !info.IsDir() {
			return "", errors.New("invalid certificate generation directory")
		}
		for i, name := range names {
			path := filepath.Join(target, name)
			st, err := os.Lstat(path)
			if err != nil || !st.Mode().IsRegular() {
				return "", errors.New("invalid staged certificate file")
			}
			stored, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(stored, data[i]) {
				return "", errors.New("existing certificate generation differs from source")
			}
		}
		return id, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	tmp, err := os.MkdirTemp(dir, ".jdmc-tls-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if err = os.Chmod(tmp, 0750); err != nil {
		return "", err
	}
	for i, name := range names {
		filename := filepath.Join(tmp, name)
		file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return "", err
		}
		if _, err = file.Write(data[i]); err == nil {
			err = file.Chmod(0640)
		}
		if err == nil {
			err = file.Sync()
		}
		ce := file.Close()
		if err != nil {
			return "", err
		}
		if ce != nil {
			return "", ce
		}
	}
	if err = os.Rename(tmp, target); err != nil {
		return "", err
	}
	return id, nil
}

func switchPair(dir, id string) error { return switchGeneration(dir, "current", id) }

func switchGeneration(dir, name, id string) error {
	if !validGeneration.MatchString(id) {
		return errors.New("unexpected certificate generation")
	}
	tmp, err := os.MkdirTemp(dir, ".pointer-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	link := filepath.Join(tmp, name)
	if err = os.Symlink(id, link); err != nil {
		return err
	}
	return os.Rename(link, filepath.Join(dir, name))
}

var managedCertLine = regexp.MustCompile(`^\s*(tls_cert|tls_key)\s*=\s*("([^"]*)"|'([^']*)')\s*(#.*)?$`)

// Re-point only the two installer-owned default TLS attributes in a dry-run
// candidate. The TOML on disk (including SNI and any custom routes) stays intact.
func candidateTLS(src []byte, id string) ([]byte, error) {
	lines := strings.Split(string(src), "\n")
	listener := false
	seen := map[string]bool{}
	for i, line := range lines {
		uncommented, _, _ := strings.Cut(strings.TrimSpace(line), "#")
		if s := strings.TrimSpace(uncommented); strings.HasPrefix(s, "[") {
			listener = s == "[listener]"
			continue
		}
		if !listener {
			continue
		}
		m := managedCertLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name := map[string]string{"tls_cert": "server.crt", "tls_key": "server.key"}[m[1]]
		old := filepath.Join(siteTLS, name)
		if m[3]+m[4] == filepath.Join("/var/lib/jumpwaf/tls", name) {
			old = m[3] + m[4]
		}
		if m[3]+m[4] != old {
			continue
		}
		seen[m[1]] = true
		lines[i] = strings.Replace(line, old, filepath.Join(siteTLS, id, name), 1)
	}
	if len(seen) != 2 {
		return nil, errors.New("the active default certificate is managed in JumpGate; reconcile it with the JDMC site certificate before rotating")
	}
	return []byte(strings.Join(lines, "\n")), nil
}

func legacyControl(args []string) error {
	test := len(args) == 1 && args[0] == "-t"
	reload := len(args) == 2 && args[0] == "-s" && args[1] == "reload"
	if !test && !reload {
		return errors.New("JDMC gateway compatibility supports only nginx -t and nginx -s reload")
	}
	var old, next, oldGM, nextGM string
	if os.Getenv("JUMPGATE_COMPAT_PORTS") == "1" {
		if os.Geteuid() != 0 || os.Getegid() != serviceID {
			return errors.New("JDMC access management requires the installer gateway execution identity")
		}
		lock, err := os.OpenFile(controlTLS+"/.jdmc.lock", os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		defer lock.Close()
		if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
			return err
		}
		oldGM, nextGM, err = prepareTLCP()
		if err != nil {
			return err
		}
		cert, key, err := sourcePair()
		if err != nil {
			return err
		}
		if len(cert) > 0 && setting("HTTPS_PORT", "0") != "0" {
			old, err = os.Readlink(controlTLS + "/current")
			if err != nil || !validGeneration.MatchString(old) {
				return errors.New("missing managed HTTPS certificate generation")
			}
			next, err = stagePair(controlTLS, cert, key)
			if err != nil {
				return err
			}
		}
	}
	disk, err := subprocess("/bin/cat", []string{configPath}, nil)
	if err != nil {
		return err
	}
	// The control API accepts only flattened TOML. Resolve includes on the
	// local filesystem with the same identity as the daemon, never via RPC.
	if splitSource(disk) {
		disk, err = subprocess("/usr/local/bin/jumpgate", []string{"check", "--print", configPath}, nil)
		if err != nil {
			return fmt.Errorf("expand JumpGate source: %w", err)
		}
	}
	if next != "" && next != old {
		disk, err = candidateTLS(disk, next)
		if err != nil {
			return err
		}
	}
	out, err := ctl(disk, "validate", "-")
	if err != nil {
		return fmt.Errorf("JumpGate configuration did not validate: %w", err)
	}
	var validation struct {
		Valid    bool
		Revision uint64
	}
	if err = json.Unmarshal(out, &validation); err != nil || !validation.Valid || validation.Revision == 0 {
		return errors.New("unexpected JumpGate validation response")
	}
	if test {
		fmt.Println("JumpGate configuration and configured site certificate validated")
		return nil
	}
	changed := next != "" && next != old
	gmChanged := nextGM != "" && nextGM != oldGM
	if changed {
		if err = switchPair(controlTLS, next); err != nil {
			return err
		}
	}
	if gmChanged {
		if err = switchGeneration(controlTLS, "tlcp", nextGM); err != nil {
			if changed {
				return errors.Join(err, switchPair(controlTLS, old))
			}
			return err
		}
	}
	if _, err = ctl(nil, "reload", "--if-revision", strconv.FormatUint(validation.Revision, 10)); err != nil {
		if changed {
			err = errors.Join(err, switchPair(controlTLS, old))
		}
		if gmChanged {
			if oldGM == "" {
				err = errors.Join(err, os.Remove(controlTLS+"/tlcp"))
			} else {
				err = errors.Join(err, switchGeneration(controlTLS, "tlcp", oldGM))
			}
		}
		return fmt.Errorf("JumpGate reload failed: %w", err)
	}
	fmt.Println("JumpGate daemon reloaded the gateway configuration")
	return nil
}
