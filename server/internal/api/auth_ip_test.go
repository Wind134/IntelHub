package api

import (
	"net/http/httptest"
	"testing"
)

func TestClientIPIgnoresSpoofedForwardedHeaders(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.10:443"
	r.Header.Set("X-Forwarded-For", "1.2.3.4")
	r.Header.Set("CF-Connecting-IP", "9.9.9.9")
	if got := clientIP(r); got != "203.0.113.10" {
		t.Fatalf("public peer should use RemoteAddr host, got %q", got)
	}
}

func TestClientIPTrustsForwardedHeadersFromLoopback(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 10.0.0.1")
	if got := clientIP(r); got != "1.2.3.4" {
		t.Fatalf("loopback proxy should use first XFF hop, got %q", got)
	}

	r2 := httptest.NewRequest("GET", "/", nil)
	r2.RemoteAddr = "127.0.0.1:1234"
	r2.Header.Set("CF-Connecting-IP", "198.51.100.7")
	if got := clientIP(r2); got != "198.51.100.7" {
		t.Fatalf("loopback proxy should prefer CF-Connecting-IP, got %q", got)
	}
}

func TestShouldSuppressPushStatuses(t *testing.T) {
	for _, st := range []string{"cooled_down", "archived", "silent_baseline"} {
		if !shouldSuppressPush(st) {
			t.Fatalf("expected pushStatus %q to be suppressed", st)
		}
	}
	for _, st := range []string{"pushed", "digested", ""} {
		if shouldSuppressPush(st) {
			t.Fatalf("expected pushStatus %q not to be suppressed", st)
		}
	}
}
