package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Somilg11/trafik"
)

type stub struct {
	decision trafik.Decision
	err      error
}

func (s stub) Allow(context.Context, string) (trafik.Decision, error) { return s.decision, s.err }
func (s stub) AllowN(context.Context, string, int64) (trafik.Decision, error) {
	return s.decision, s.err
}
func TestMiddleware(t *testing.T) {
	for _, tc := range []struct {
		name   string
		store  stub
		keyErr error
		status int
		retry  string
	}{
		{name: "allow", store: stub{decision: trafik.Decision{Allowed: true}}, status: 200},
		{name: "deny", store: stub{decision: trafik.Decision{RetryAfter: 1500 * time.Millisecond}}, status: 429, retry: "2"},
		{name: "storage failure", store: stub{err: errors.New("outage")}, status: 503},
		{name: "bad identity", keyErr: errors.New("missing"), status: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := New(tc.store, func(*http.Request) (string, error) { return "key", tc.keyErr })(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
			if w.Code != tc.status || w.Header().Get("Retry-After") != tc.retry {
				t.Fatalf("%d %v", w.Code, w.Header())
			}
		})
	}
}
func TestRemoteIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "[::1]:123"
	r.Header.Set("X-Forwarded-For", "attacker")
	key, err := RemoteIP(r)
	if err != nil || key != "::1" {
		t.Fatalf("%q %v", key, err)
	}
	r.RemoteAddr = "bad"
	if _, err := RemoteIP(r); err == nil {
		t.Fatal("bad address accepted")
	}
}

func TestHTTPWithRealLimiter(t *testing.T) {
	now := time.Unix(0, 0)
	limiter, err := trafik.New(trafik.Config{Algorithm: trafik.TokenBucket, Limit: 2, Window: time.Second, Clock: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer limiter.Close()
	handler := New(limiter, RemoteIP)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	send := func(peer, forwarded string) (int, string) {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = peer
		r.Header.Set("X-Forwarded-For", forwarded)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code, w.Header().Get("Retry-After")
	}
	for i := 0; i < 2; i++ {
		if status, _ := send("192.0.2.1:1000", ""); status != 204 {
			t.Fatal(status)
		}
	}
	if status, retry := send("192.0.2.1:2000", "198.51.100.99"); status != 429 || retry != "1" {
		t.Fatalf("forwarded header bypassed quota: %d %s", status, retry)
	}
	if status, _ := send("192.0.2.2:1000", ""); status != 204 {
		t.Fatal("independent peer denied")
	}
	now = now.Add(500 * time.Millisecond)
	if status, _ := send("192.0.2.1:1000", ""); status != 204 {
		t.Fatal("refill not visible through HTTP")
	}
	limiter.Close()
	if status, _ := send("192.0.2.1:1000", ""); status != 503 {
		t.Fatal("closed backend did not fail closed")
	}
}

func TestRemoteIPForms(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"192.0.2.1:123", "192.0.2.1"},
		{"[2001:0db8:0:0:0:0:0:1]:123", "2001:db8::1"},
		{"[::ffff:192.0.2.1]:123", "192.0.2.1"},
		{"[fe80::1%en0]:123", "fe80::1%en0"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.input
		got, err := RemoteIP(r)
		if err != nil || got != tc.want {
			t.Fatalf("%s: %s %v", tc.input, got, err)
		}
	}
}

func TestNilDependencies(t *testing.T) {
	var typedNil *trafik.Memory
	var typedHandler *http.ServeMux
	for _, construct := range []func(){
		func() { New(nil, RemoteIP) },
		func() { New(typedNil, RemoteIP) },
		func() { New(stub{}, nil) },
		func() { New(stub{}, RemoteIP)(nil) },
		func() { New(stub{}, RemoteIP)(typedHandler) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("nil dependency accepted")
				}
			}()
			construct()
		}()
	}
}

func TestRetryAfterMaximumDuration(t *testing.T) {
	handler := New(stub{decision: trafik.Decision{RetryAfter: time.Duration(1<<63 - 1)}}, func(*http.Request) (string, error) { return "k", nil })(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("denied request passed through") }))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 429 || w.Header().Get("Retry-After") != "9223372037" {
		t.Fatalf("retry overflow: %d %s", w.Code, w.Header().Get("Retry-After"))
	}
}

func TestInvalidIdentityDoesNotSpendQuota(t *testing.T) {
	for _, key := range []string{"", strings.Repeat("x", 1025)} {
		limiter, err := trafik.New(trafik.Config{Algorithm: trafik.FixedWindow, Limit: 1, Window: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		handler := New(limiter, func(*http.Request) (string, error) { return key, nil })(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("invalid identity reached handler") }))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != 400 || limiter.Stats().Keys != 0 {
			t.Fatalf("invalid identity changed state: status=%d keys=%d", w.Code, limiter.Stats().Keys)
		}
		limiter.Close()
	}
}
