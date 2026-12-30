package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"
)

func jdmcServerName() string {
	if os.Getenv("JUMPGATE_COMPONENT_LAYOUT") == "consolidated" {
		return setting("JUMPGATE_JDMC_SERVER_NAME", "jdmc.host.internal")
	}
	return setting("JUMPGATE_JDMC_SERVER_NAME", "host.docker.internal")
}

// The deployment pins JDMC's locally installed public certificate. Conventional
// publicly trusted certificates are verified through the system trust store.
func jdmcTLS(certPath, serverName string) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, ServerName: serverName, InsecureSkipVerify: true, // verification below includes the packaged self-signed identity
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("missing JDMC certificate")
			}
			leaf := cs.PeerCertificates[0]
			now := time.Now()
			chain := x509.NewCertPool()
			for _, c := range cs.PeerCertificates[1:] {
				chain.AddCert(c)
			}
			_, err := leaf.Verify(x509.VerifyOptions{DNSName: serverName, Intermediates: chain, CurrentTime: now})
			if err == nil {
				return nil
			}
			pin, e := os.ReadFile(certPath)
			if e != nil {
				return fmt.Errorf("JDMC certificate trust: %w", err)
			}
			b, _ := pem.Decode(pin)
			if b == nil || b.Type != "CERTIFICATE" || !bytes.Equal(b.Bytes, leaf.Raw) || now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
				return errors.New("JDMC certificate does not match installed identity or validity period")
			}
			return nil
		},
	}
}

type fileReply struct {
	name   string
	header http.Header
}

func (e *fileReply) Error() string { return "authorized internal file" }
func parsePrivateTarget(value string) (string, error) {
	if !strings.HasPrefix(value, "/private-media/") {
		return "", errors.New("unexpected internal redirect")
	}
	raw := strings.TrimPrefix(value, "/private-media/")
	if strings.ContainsAny(raw, "?#") {
		return "", errors.New("invalid private file path")
	}
	p, e := url.PathUnescape(raw)
	if e != nil || !safeName(p) {
		return "", errors.New("invalid private file path")
	}
	return p, nil
}
func (s *site) backend(address string, private bool, tlsConfig *tls.Config) http.Handler {
	target, _ := url.Parse(address)
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.TLSClientConfig = tlsConfig
	t.ResponseHeaderTimeout = 600 * time.Second
	t.DisableCompression = true
	t.MaxIdleConnsPerHost = 32
	return &httputil.ReverseProxy{Transport: t, Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(target)
		p.Out.Host = p.In.Host
		for _, k := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
			if v := p.In.Header.Get(k); v != "" {
				p.Out.Header.Set(k, v)
			}
		}
	}, ModifyResponse: func(r *http.Response) error {
		redirect := r.Header.Get("X-Accel-Redirect")
		if redirect == "" {
			return nil
		}
		if !private || len(r.Header.Values("X-Accel-Redirect")) != 1 || r.StatusCode < 200 || r.StatusCode >= 300 {
			return errors.New("unexpected internal download response")
		}
		name, e := parsePrivateTarget(redirect)
		if e != nil {
			return e
		}
		h := make(http.Header)
		for _, k := range []string{"Content-Type", "Content-Disposition", "Content-Encoding", "Cache-Control", "Set-Cookie", "Vary"} {
			for _, v := range r.Header.Values(k) {
				h.Add(k, v)
			}
		}
		return &fileReply{name: name, header: h}
	}, ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
		var f *fileReply
		if errors.As(err, &f) {
			for k, v := range f.header {
				w.Header()[k] = v
			}
			if !servePrivateFile(w, r, s.media, f.name) {
				for k := range f.header {
					w.Header().Del(k)
				}
				http.NotFound(w, r)
			}
			return
		}
		log.Printf("JumpServer %s upstream: %s", target.Host, err)
		http.Error(w, "Bad gateway", 502)
	}}
}
