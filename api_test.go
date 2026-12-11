package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidatedURL(t *testing.T) {
	const destination = "https://example.com/report?q=two%20words#details"
	got, err := validatedURL("  " + destination + " ")
	if err != nil || got != destination {
		t.Fatalf("valid destination returned %q, %v", got, err)
	}
	for _, raw := range []string{
		"/relative", "javascript:alert(1)", "file:///notes.txt", "https://",
		"https://user:password@example.com/", "https://example.com:70000/",
		"https://example.com/a b", "https://example.com/" + strings.Repeat("a", 2048),
	} {
		if _, err := validatedURL(raw); err == nil {
			t.Errorf("accepted invalid URL %q", raw)
		}
	}
}

func TestDashboardAuthentication(t *testing.T) {
	app := shortener{apiKey: "test-dashboard-key"}
	check := app.authorize(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	for _, tt := range []struct {
		header string
		status int
	}{
		{"", http.StatusUnauthorized},
		{"Bearer wrong", http.StatusUnauthorized},
		{"Bearer test-dashboard-key", http.StatusNoContent},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
		req.Header.Set("Authorization", tt.header)
		res := httptest.NewRecorder()
		check.ServeHTTP(res, req)
		if res.Code != tt.status {
			t.Errorf("authentication returned %d, want %d", res.Code, tt.status)
		}
	}
}

func TestClientIPNormalizesIPv4MappedAddresses(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "192.0.2.10:2000"
	req.Header.Set("X-Client-IP", "::ffff:192.0.2.20")
	if got := clientIP(req); got != "192.0.2.20" {
		t.Errorf("clientIP = %q, want normalized forwarded address", got)
	}
	req.Header.Set("X-Client-IP", "invalid")
	if got := clientIP(req); got != "192.0.2.10" {
		t.Errorf("clientIP = %q, want remote address", got)
	}
}
