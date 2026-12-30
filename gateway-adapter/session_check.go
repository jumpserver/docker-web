package main

import (
	"context"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"time"
)

// This endpoint runs on the private adapter, never on the public listener.
// Send only the host application's login cookie(s) and the opaque binding
// from the local ticket issuer. The WAF bearer stays in the console process.
func newSessionCheck(origin string) http.Handler {
	transport := &http.Transport{
		DialContext:     (&net.Dialer{Timeout: time.Second}).DialContext,
		MaxConnsPerHost: 16, MaxIdleConnsPerHost: 4, IdleConnTimeout: 30 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
	}
	return sessionCheck(origin, transport)
}

func sessionCheck(origin string, core http.RoundTripper) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		peer, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || !net.ParseIP(peer).IsLoopback() || r.Host != adapterAddress || r.Method != http.MethodGet ||
			r.URL.RequestURI() != "/v1/session" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		binding := r.Header.Get("X-JumpWAF-Binding")
		client := r.Header.Get("X-Forwarded-For")
		cookie := r.Header.Get("Cookie")
		if len(binding) != 64 || net.ParseIP(client) == nil || len(cookie) == 0 || len(cookie) > 16<<10 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if _, err := hex.DecodeString(binding); err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2500*time.Millisecond)
		defer cancel()
		// RoundTrip never follows redirects, uses no environment proxy, and
		// never forwards a Core response body, Set-Cookie or arbitrary headers.
		// This internal GET path is shared by both Core releases. Never retry authentication.
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://core:8080/api/v1/common/jumpwaf/sso/", nil)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		req.Host = strings.TrimPrefix(origin, "https://")
		req.Header.Set("Cookie", cookie)
		req.Header.Set("User-Agent", r.UserAgent())
		req.Header.Set("X-Forwarded-For", client)
		req.Header.Set("X-Real-IP", client)
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-JumpWAF-Binding", binding)
		req.Header.Set("Origin", origin)
		req.Header.Set("Accept", "application/json")
		resp, err := core.RoundTrip(req)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusNoContent:
			w.WriteHeader(http.StatusNoContent)
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusLocked:
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
}
