package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeCore func(*http.Request) (*http.Response, error)

func (fn fakeCore) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestBoundSessionCheck(t *testing.T) {
	const origin = "https://console.example:9443"
	binding := strings.Repeat("0f", 32)
	code, calls := 204, 0
	s := site{sessionCheck: sessionCheck(origin, fakeCore(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.String() != "http://core:8080/api/v1/common/jumpwaf/sso/" || r.Host != "console.example:9443" {
			t.Fatal("incorrect Core target")
		}
		for name, want := range map[string]string{
			"Cookie": "session=browser", "X-JumpWAF-Binding": binding, "Origin": origin, "X-Forwarded-For": "2001:db8::3",
			"X-Forwarded-Proto": "https", "X-Real-IP": "2001:db8::3", "User-Agent": "test-browser",
			"Authorization": "", "Proxy-Authorization": "", "X-Other": "",
		} {
			if r.Header.Get(name) != want {
				t.Fatalf("unexpected header %s", name)
			}
		}
		if _, ok := r.Context().Deadline(); !ok {
			t.Fatal("missing deadline")
		}
		if code == 0 {
			return nil, errors.New("offline")
		}
		return &http.Response{StatusCode: code, Header: http.Header{"Location": {"https://other.example"}, "Set-Cookie": {"bad=1"}}, Body: io.NopCloser(strings.NewReader("must not leave Core"))}, nil
	}))}
	makeRequest := func() *http.Request {
		r := httptest.NewRequest("GET", "/v1/session", nil)
		r.RemoteAddr = "127.0.0.1:53411"
		r.Host = adapterAddress
		for name, value := range map[string]string{"Authorization": "Bearer must-not-leave", "Proxy-Authorization": "forbidden", "Cookie": "session=browser", "X-JumpWAF-Binding": binding, "Origin": "https://other.example", "X-Forwarded-For": "2001:db8::3", "User-Agent": "test-browser", "X-Other": "private"} {
			r.Header.Set(name, value)
		}
		return r
	}
	for _, modify := range []func(*http.Request){
		func(r *http.Request) { r.RemoteAddr = "192.0.2.3:53411" },
		func(r *http.Request) { r.Host = "other.example" },
		func(r *http.Request) { r.Method = "POST" },
		func(r *http.Request) { r.URL.RawQuery = "a=1" },
		func(r *http.Request) { r.Header.Del("Cookie") },
		func(r *http.Request) { r.Header.Set("X-Forwarded-For", "bad address") },
		func(r *http.Request) { r.Header.Set("X-JumpWAF-Binding", strings.Repeat("q", 64)) },
	} {
		r := makeRequest()
		modify(r)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 403 || calls != 0 {
			t.Fatalf("invalid check reached Core: %d %d", w.Code, calls)
		}
	}
	for from, want := range map[int]int{204: 204, 403: 401, 401: 401, 423: 401, 200: 503, 404: 503, 302: 503, 500: 503, 0: 503} {
		code = from
		w := httptest.NewRecorder()
		s.ServeHTTP(w, makeRequest())
		if w.Code != want || w.Body.Len() != 0 || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Location") != "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("Core %d => %d, want %d", from, w.Code, want)
		}
	}
}
