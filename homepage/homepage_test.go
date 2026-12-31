package homepage

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
)

// openTestDB opens an isolated database under a temp HOME.
func openTestDB(t *testing.T) *db.DB {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	database, err := db.Open()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

func TestServiceURL(t *testing.T) {
	cases := []struct {
		name   string
		svc    db.Service
		domain string
		want   string
	}{
		{"wired http service uses Traefik FQDN", db.Service{Name: "Sonarr", Host: "192.168.0.101", Port: 8989, Scheme: "http"}, "phoenix.arpa", "https://sonarr.phoenix.arpa"},
		{"https scheme also uses FQDN", db.Service{Name: "Proxmox Web UI", Host: "192.168.0.42", Port: 8006, Scheme: "https"}, "phoenix.arpa", "https://proxmox-web-ui.phoenix.arpa"},
		{"no domain falls back to direct host:port", db.Service{Name: "Sonarr", Host: "192.168.0.101", Port: 8989, Scheme: "http"}, "", "http://192.168.0.101:8989"},
		{"empty scheme defaults to http", db.Service{Name: "Sonarr", Host: "192.168.0.101", Port: 8989, Scheme: ""}, "", "http://192.168.0.101:8989"},
		{"tcp service has no clickable URL", db.Service{Name: "Postgres", Host: "192.168.0.20", Port: 5432, Scheme: "tcp"}, "phoenix.arpa", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ServiceURL(tc.svc, tc.domain); got != tc.want {
				t.Errorf("ServiceURL = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBuildCardsSortingAndStatus(t *testing.T) {
	services := []db.Service{
		{ID: 1, Name: "zeta", Host: "10.0.0.1", Port: 80, Scheme: "http", Enabled: true},
		{ID: 2, Name: "Alpha", Host: "10.0.0.2", Port: 80, Scheme: "http", Enabled: true},
		{ID: 3, Name: "old", Host: "10.0.0.3", Port: 80, Scheme: "http", Enabled: false},
	}
	live := map[int64]ProbeResult{
		1: {Up: true, LatencyMs: 12},
		2: {Up: false},
	}
	cards := BuildCards(services, "home.arpa", live)

	// Enabled first, then case-insensitive name order; disabled last.
	if cards[0].Name != "Alpha" || cards[1].Name != "zeta" || cards[2].Name != "old" {
		t.Errorf("unexpected order: %+v", cards)
	}
	if cards[0].Status != "down" || cards[0].Latency != "" {
		t.Errorf("Alpha status = %q/%q, want down/empty", cards[0].Status, cards[0].Latency)
	}
	if cards[1].Status != "up" || cards[1].Latency != "12ms" {
		t.Errorf("zeta status = %q/%q, want up/12ms", cards[1].Status, cards[1].Latency)
	}
	if !cards[2].Disabled {
		t.Error("old should be marked disabled")
	}
	// No live data → unknown.
	if cards[2].Status != "unknown" {
		t.Errorf("no probe data should be unknown, got %q", cards[2].Status)
	}
}

func TestRenderHTMLEscapesAndLinks(t *testing.T) {
	cards := []Card{
		{Name: "Sonarr <b>", URL: "https://sonarr.phoenix.arpa", Addr: "192.168.0.101:8989", Status: "up", Latency: "5ms", Scheme: "http", Tunnel: true, SSO: true},
		{Name: "Postgres", Addr: "192.168.0.20:5432", Status: "down", Scheme: "tcp"},
	}
	html, err := Render("My Lab", "phoenix.arpa", cards)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	for _, want := range []string{
		"<title>My Lab</title>",
		`href="https://sonarr.phoenix.arpa"`,
		"Sonarr &lt;b&gt;", // HTML-escaped name
		"1/2 services up",
		"phoenix.arpa",
		"refresh", // auto-refresh meta
		"tunnel",  // badges
		"sso",
		"192.168.0.20:5432", // tcp service shows addr, no link
	} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML missing %q", want)
		}
	}
	if strings.Contains(html, "Sonarr <b>") {
		t.Error("name must be HTML-escaped")
	}
	// TCP card must not be a link.
	if strings.Contains(html, `href="192.168.0.20:5432"`) || strings.Contains(html, "href=\"tcp") {
		t.Error("tcp service must not render a link")
	}
}

func TestProbeAll(t *testing.T) {
	// A listener that accepts, and a port that refuses.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	openPort := ln.Addr().(*net.TCPAddr).Port

	services := []db.Service{
		{ID: 1, Name: "up", Host: "127.0.0.1", Port: openPort, Enabled: true},
		{ID: 2, Name: "down", Host: "127.0.0.1", Port: 1, Enabled: true}, // port 1 refuses
		{ID: 3, Name: "disabled", Host: "127.0.0.1", Port: openPort, Enabled: false},
	}
	results := ProbeAll(services)
	if !results[1].Up {
		t.Error("open port should probe up")
	}
	if results[2].Up {
		t.Error("refused port should probe down")
	}
	if _, ok := results[3]; ok {
		t.Error("disabled services must not be probed")
	}
}

func TestServerCachesAndServes(t *testing.T) {
	database := openTestDB(t)
	if _, err := database.SaveService(db.Service{
		Name: "Sonarr", Host: "127.0.0.1", Port: 1, Scheme: "http", Enabled: true,
	}); err != nil {
		t.Fatalf("SaveService: %v", err)
	}

	cfg := &config.Config{}
	cfg.Globals.Domain = "phoenix.arpa"
	cfg.Homepage.Title = "Test Lab"
	srv := NewServer(database, cfg)
	// Deterministic probes: no real dialing in this test.
	probeCalls := 0
	srv.probeFunc = func(services []db.Service) map[int64]ProbeResult {
		probeCalls++
		return map[int64]ProbeResult{1: {Up: true, LatencyMs: 3}}
	}

	// First render probes; second within TTL uses the cache.
	html1, err := srv.RenderOnce()
	if err != nil {
		t.Fatalf("RenderOnce: %v", err)
	}
	html2, err := srv.RenderOnce()
	if err != nil {
		t.Fatalf("RenderOnce 2: %v", err)
	}
	if probeCalls != 1 {
		t.Errorf("probeFunc called %d times, want 1 (cache)", probeCalls)
	}
	if html1 != html2 {
		t.Error("cached render should be identical")
	}
	if !strings.Contains(html1, "Test Lab") || !strings.Contains(html1, "https://sonarr.phoenix.arpa") {
		t.Errorf("render missing expected content:\n%s", html1)
	}

	// After TTL expiry it re-probes.
	srv.cachedAt = time.Now().Add(-CacheTTL - time.Second)
	if _, err := srv.RenderOnce(); err != nil {
		t.Fatalf("RenderOnce after expiry: %v", err)
	}
	if probeCalls != 2 {
		t.Errorf("probeFunc called %d times after expiry, want 2", probeCalls)
	}

	// HTTP handler serves the page on / and 404s elsewhere.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("GET / = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("Content-Type = %q", ct)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /nope = %d, want 404", rec.Code)
	}
}
