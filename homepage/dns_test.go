package homepage

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
)

// testRootPEM generates a self-signed root certificate for profile tests.
func testRootPEM(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Root CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// dnsTestServer builds a homepage server with DNS configured.
func dnsTestServer(t *testing.T) *Server {
	t.Helper()
	cfg := &config.Config{}
	cfg.Homepage.Title = "Homelab"
	cfg.Globals.Domain = "example.com"
	cfg.Traefik.IngressIP = "192.0.2.1"
	cfg.Technitium.URL = "http://192.168.0.53:5380"
	cfg.Technitium.DoHURL = "https://dns.example.com/dns-query"
	srv := NewServer(nil, cfg)
	srv.rootPEM = func(ctx context.Context) ([]byte, error) { return testRootPEM(t), nil }
	return srv
}

func get(t *testing.T, srv *Server, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestDNSPageConfigured(t *testing.T) {
	srv := dnsTestServer(t)
	rec := get(t, srv, "/dns", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"192.168.0.53",                              // server address shown
		"Install DNS profile",                       // one-tap button
		"/dns/apple.mobileconfig",                   // profile link
		"data:image/png;base64",                     // QR code present
		"http://example.com/dns/apple.mobileconfig", // absolute URL from request host
		"Configure DNS",                             // manual instructions
		"DNS setup",                                 // page renders
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("content-type = %q", ct)
	}
}

func TestDNSPageHonorsForwardedProto(t *testing.T) {
	srv := dnsTestServer(t)
	rec := get(t, srv, "/dns", map[string]string{"X-Forwarded-Proto": "https"})
	if !strings.Contains(rec.Body.String(), "https://example.com/dns/apple.mobileconfig") {
		t.Error("profile URL should use https behind a TLS-terminating proxy")
	}
}

func TestDNSPageManualOnly(t *testing.T) {
	cfg := &config.Config{}
	cfg.Technitium.URL = "http://192.168.0.53:5380"
	srv := NewServer(nil, cfg) // no doh_url, no step-ca
	rec := get(t, srv, "/dns", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Configure DNS → Manual") {
		t.Error("manual iOS instructions missing")
	}
	if strings.Contains(body, "Install DNS profile") {
		t.Error("one-tap button should not render without DoH configured")
	}
}

func TestDNSPageNotConfigured(t *testing.T) {
	srv := NewServer(nil, &config.Config{})
	rec := get(t, srv, "/dns", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "DNS not configured") {
		t.Error("unconfigured page should explain how to configure DNS")
	}
}

func TestAppleProfile(t *testing.T) {
	srv := dnsTestServer(t)
	rec := get(t, srv, "/dns/apple.mobileconfig", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/x-apple-aspen-config" {
		t.Errorf("content-type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != "" {
		t.Errorf("content-disposition = %q, want empty (attachment breaks iOS profile install)", cd)
	}
	body := rec.Body.String()
	if err := xml.Unmarshal([]byte(body), &struct{}{}); err != nil {
		t.Fatalf("profile is not valid XML: %v", err)
	}
	for _, want := range []string{
		"com.apple.dnsSettings.managed",
		"com.apple.security.root",
		"https://dns.example.com/dns-query",
		"argus.dns.example.com",
		"Homelab DNS",
		"Homelab Root CA",
		"<key>DNSSettings</key>",
		"<key>DNSProtocol</key>",
		"<key>ServerAddresses</key>",
		"<string>192.0.2.1</string>",
		"<key>ServerURL</key>",
		"<key>PayloadScope</key>",
		"<string>System</string>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("profile missing %q", want)
		}
	}
	for _, bad := range []string{"<key>DNSettings</key>", "DNSServerAddresses", "DNSOverHTTPS"} {
		if strings.Contains(body, bad) {
			t.Errorf("profile contains invalid key %q", bad)
		}
	}
}

func TestAppleProfileNotConfigured(t *testing.T) {
	// No doh_url.
	cfg := &config.Config{}
	cfg.Technitium.URL = "http://192.168.0.53:5380"
	srv := NewServer(nil, cfg)
	srv.rootPEM = func(ctx context.Context) ([]byte, error) { return testRootPEM(t), nil }
	if rec := get(t, srv, "/dns/apple.mobileconfig", nil); rec.Code != http.StatusNotFound {
		t.Errorf("no doh_url: status = %d, want 404", rec.Code)
	}

	// doh_url set but no step-ca.
	cfg2 := &config.Config{}
	cfg2.Technitium.URL = "http://192.168.0.53:5380"
	cfg2.Technitium.DoHURL = "https://dns.example.com/dns-query"
	srv2 := NewServer(nil, cfg2) // StepCA.URL empty → rootPEM nil
	if rec := get(t, srv2, "/dns/apple.mobileconfig", nil); rec.Code != http.StatusNotFound {
		t.Errorf("no step-ca: status = %d, want 404", rec.Code)
	}
}

func TestAppleProfileRootError(t *testing.T) {
	srv := dnsTestServer(t)
	srv.rootPEM = func(ctx context.Context) ([]byte, error) { return nil, errors.New("ca down") }
	rec := get(t, srv, "/dns/apple.mobileconfig", nil)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "ca down") {
		t.Error("error body should explain the failure")
	}
}

func TestDNSIdentifier(t *testing.T) {
	cases := []struct {
		domain string
		want   string
	}{
		{"example.com", "argus.dns.example.com"},
		{"Phoenix_Arpa!", "argus.dns.phoenix-arpa"},
		{"", "argus.dns.local"},
		{"  ", "argus.dns.local"},
	}
	for _, tc := range cases {
		srv := &Server{domain: tc.domain}
		if got := srv.dnsIdentifier(); got != tc.want {
			t.Errorf("dnsIdentifier(%q) = %q, want %q", tc.domain, got, tc.want)
		}
	}
}

func TestIndexStillWorksAndUnknownPath404(t *testing.T) {
	srv := dnsTestServer(t)
	srv.probeFunc = func([]db.Service) map[int64]ProbeResult { return nil }
	if rec := get(t, srv, "/", nil); rec.Code != http.StatusOK {
		t.Errorf("index status = %d", rec.Code)
	} else if !strings.Contains(rec.Body.String(), "DNS setup") {
		t.Error("index should link to the DNS setup page")
	}
	if rec := get(t, srv, "/nope", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown path status = %d, want 404", rec.Code)
	}
}
