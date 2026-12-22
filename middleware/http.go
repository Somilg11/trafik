// Package middleware provides optional fail-closed net/http admission control.
package middleware

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"strconv"
	"time"

	"github.com/Somilg11/trafik"
)

// KeyFunc extracts a trusted identity. Errors result in HTTP 400 without storage
// access. Authenticate before using an identity from request headers.
type KeyFunc func(*http.Request) (string, error)

// RemoteIP uses the canonical direct TCP peer IP, preserving IPv6 zone IDs.
// It never trusts forwarded headers. Behind a trusted proxy, supply a key
// extractor with an explicit proxy trust policy.
func RemoteIP(r *http.Request) (string, error) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "", fmt.Errorf("invalid remote address: %w", err)
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return "", fmt.Errorf("invalid remote IP: %w", err)
	}
	return address.Unmap().String(), nil
}

// New wraps a handler with unit-cost admission. Denials return 429 and a
// Retry-After delay rounded up to whole seconds. Limiter errors return 503.
// Nil dependencies panic at construction, never during a request.
func New(l trafik.Limiter, key KeyFunc) func(http.Handler) http.Handler {
	if nilValue(l) || key == nil {
		panic("trafik: middleware requires limiter and key extractor")
	}
	return func(next http.Handler) http.Handler {
		if nilValue(next) {
			panic("trafik: middleware requires handler")
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			k, err := key(r)
			if err != nil || k == "" || len(k) > 1024 {
				http.Error(w, "invalid rate limit identity", http.StatusBadRequest)
				return
			}
			d, err := l.Allow(r.Context(), k)
			if err != nil {
				http.Error(w, "rate limiter unavailable", http.StatusServiceUnavailable)
				return
			}
			if !d.Allowed {
				seconds := d.RetryAfter / time.Second
				if d.RetryAfter%time.Second > 0 {
					seconds++
				}
				if seconds < 1 {
					seconds = 1
				}
				w.Header().Set("Retry-After", strconv.FormatInt(int64(seconds), 10))
				http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Interfaces containing typed nil values are non-nil interfaces. Detect them at
// construction so a missing backend or handler cannot become a request-time panic.
func nilValue(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}
