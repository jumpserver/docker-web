package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

func run() error {
	if filepath.Base(os.Args[0]) == "nginx" {
		return legacyControl(os.Args[1:])
	}
	if os.Geteuid() == 0 && (len(os.Args) == 1 || os.Args[1] == "check-migration") {
		if len(os.Args) == 1 && os.Getenv("JUMPWAF_COMPAT_PORTS") == "1" {
			if err := bootstrapInstalledConsole(); err != nil {
				return err
			}
			return unprivileged([]string{"serve-prepared"})
		}
		return unprivileged(os.Args[1:])
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "console":
			if len(os.Args) == 3 && os.Args[2] == "--help" {
				fmt.Println("console")
				return nil
			}
			return startConsole()
		case "stage-console":
			if len(os.Args) != 3 {
				return errors.New("stage-console requires the console index")
			}
			return stageConsole(os.Args[2])
		case "precompress":
			return precompress(os.Args[2:])
		case "check-migration":
			return initializeWithCheck(configPath, false, validateGateway)
		case "initialize-console":
			handoff := os.NewFile(3, "initial console password")
			if handoff == nil {
				return errors.New("missing installer handoff descriptor")
			}
			syscall.CloseOnExec(3)
			defer handoff.Close()
			return initializeConsole(handoff)
		case "serve-prepared":
			if os.Geteuid() == 0 {
				return errors.New("gateway must run unprivileged")
			}
		case "render":
			b, e := render(os.Getenv)
			if e == nil {
				_, e = os.Stdout.Write(b)
			}
			return e
		default:
			return errors.New("unknown adapter command")
		}
	}
	if os.Getenv("USE_LB") == "0" && os.Getenv("JUMPWAF_TRUSTED_PROXIES") == "" {
		log.Print("USE_LB=0: configure JUMPWAF_TRUSTED_PROXIES to trust forwarded client addresses; using direct peer addresses")
	}
	if len(os.Args) == 1 {
		if err := initializeConsole(nil); err != nil {
			return err
		}
	}
	args := []string{"daemon", configPath, "--socket", "/run/jumpwaf/control.sock", "--history-file", "/var/lib/jumpwaf/releases.json", "--certificate-dir", "/var/lib/jumpwaf/certificates"}
	if os.Getenv("CORE_ENABLED") == "0" && os.Getenv("USE_XPACK") != "1" {
		return syscall.Exec("/usr/local/bin/jumpwaf", append([]string{"jumpwaf"}, args...), os.Environ())
	}
	s := &site{media: directory("/opt/jumpserver/data/media")}
	if os.Getenv("CORE_ENABLED") != "0" {
		s.core = s.backend("http://core:8080", true, nil)
	}
	if os.Getenv("USE_XPACK") == "1" {
		s.jdmc = s.backend("https://host.docker.internal:9898", false, jdmcTLS("/var/lib/jumpwaf/tls/jdmc.crt", jdmcServerName()))
	}
	origin := os.Getenv("JUMPWAF_SSO_ORIGIN")
	if origin != "" {
		if err := checkOrigin(origin); err != nil {
			return err
		}
		s.sessionCheck = newSessionCheck(origin)
	}
	ln, err := net.Listen("tcp4", adapterAddress)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 65 * time.Second, MaxHeaderBytes: 64 << 10}
	errs := make(chan error, 1)
	go func() { errs <- server.Serve(ln) }()
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	if origin != "" {
		go superviseConsole(ctx, origin)
	}
	daemon := exec.Command("/usr/local/bin/jumpwaf", args...)
	daemon.Stdout = os.Stdout
	daemon.Stderr = os.Stderr
	if err := daemon.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- daemon.Wait() }()
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = daemon.Process.Signal(syscall.SIGTERM)
		err = <-done
	case e := <-errs:
		_ = daemon.Process.Signal(syscall.SIGTERM)
		<-done
		err = fmt.Errorf("JumpServer private adapter stopped: %w", e)
	}
	_ = server.Close()
	return err
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
