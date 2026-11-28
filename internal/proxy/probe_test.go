package proxy

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbeHealthyWhenConsleeSignaturePresent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(probeSignatureHeader, "app")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	res := performProbe(context.Background(), &ProbeRequest{URL: srv.URL, RequireSig: true})
	if res.Status != "healthy" {
		t.Fatalf("expected healthy, got %q (%s)", res.Status, res.Error)
	}
}

func TestProbeUnhealthyWhenSignatureMissing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	res := performProbe(context.Background(), &ProbeRequest{URL: srv.URL, RequireSig: true})
	if res.Status != "unhealthy" {
		t.Fatalf("expected unhealthy, got %q", res.Status)
	}
	if res.Error != "missing conslee signature" {
		t.Fatalf("unexpected error: %q", res.Error)
	}
}

func TestProbeGatedOnRedirectToOtherHost(t *testing.T) {
	// A second web server on a different loopback address plays the identity
	// provider: the probe follows the redirect to another host, exactly like a
	// forward-auth layer in front of Conslee does.
	ln, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Skipf("cannot bind 127.0.0.2: %v", err)
	}
	idp := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})}}
	idp.Start()
	defer idp.Close()

	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, idp.URL+"/login", http.StatusFound)
	}))
	defer auth.Close()

	res := performProbe(context.Background(), &ProbeRequest{URL: auth.URL, RequireSig: true})
	if res.Status != "gated" {
		t.Fatalf("expected gated, got %q (%s)", res.Status, res.Error)
	}
}

func TestProbeGatedOnUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	res := performProbe(context.Background(), &ProbeRequest{URL: srv.URL, RequireSig: true})
	if res.Status != "gated" {
		t.Fatalf("expected gated, got %q (%s)", res.Status, res.Error)
	}
}

func TestProbeUnhealthyOnServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	res := performProbe(context.Background(), &ProbeRequest{URL: srv.URL, RequireSig: true})
	if res.Status != "unhealthy" {
		t.Fatalf("expected unhealthy, got %q (%s)", res.Status, res.Error)
	}
}

func TestProbeUnreachable(t *testing.T) {
	res := performProbe(context.Background(), &ProbeRequest{URL: "http://127.0.0.1:1/", RequireSig: true})
	if res.Status != "unhealthy" {
		t.Fatalf("expected unhealthy, got %q", res.Status)
	}
}

func TestProbeSuppressesWake(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get(probeAllowWakeHeader)
		w.Header().Set(probeSignatureHeader, "app")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if res := performProbe(context.Background(), &ProbeRequest{URL: srv.URL, RequireSig: true}); res.Status != "healthy" {
		t.Fatalf("expected healthy, got %q", res.Status)
	}
	if got != "false" {
		t.Fatalf("expected %s=false, got %q", probeAllowWakeHeader, got)
	}
}

func TestProbeAllowsWakeHeaderWhenRequested(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get(probeAllowWakeHeader)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if res := performProbe(context.Background(), &ProbeRequest{URL: srv.URL, AllowWake: true}); res.Status != "healthy" {
		t.Fatalf("expected healthy, got %q", res.Status)
	}
	if got != "" {
		t.Fatalf("expected no %s header, got %q", probeAllowWakeHeader, got)
	}
}

func TestIsRedirectToOtherHost(t *testing.T) {
	cases := []struct {
		requested, final string
		want             bool
	}{
		{"https://app.example.com/", "https://app.example.com/", false},
		{"https://app.example.com/", "https://auth.example.com/login", true},
		{"https://app.example.com:443/", "https://app.example.com/", false},
		{"https://app.example.com/", "", false},
		{"://broken", "https://app.example.com/", false},
	}
	for _, c := range cases {
		if got := isRedirectToOtherHost(c.requested, c.final); got != c.want {
			t.Errorf("isRedirectToOtherHost(%q, %q) = %v, want %v", c.requested, c.final, got, c.want)
		}
	}
}
