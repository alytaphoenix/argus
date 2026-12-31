// Package homepage renders and serves a dynamic homelab index page built
// from argus's inventory: every enabled service gets a card with a link to
// the right address (Traefik FQDN when wired, direct host:port otherwise)
// and a live status probe.
package homepage

import (
	"context"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
	"github.com/alytaphoenix/argus/wiring"
)

// CacheTTL is how long a rendered page is cached before live probes re-run.
const CacheTTL = 30 * time.Second

// probeTimeout bounds each live TCP probe.
const probeTimeout = 1500 * time.Millisecond

// Card is one service on the index page.
type Card struct {
	Name     string
	URL      string // clickable link (empty for non-HTTP services)
	Addr     string // host:port shown as text
	Status   string // "up", "down", "unknown"
	Latency  string // e.g. "12ms", empty when unknown
	Scheme   string
	Notes    string
	Tunnel   bool
	SSO      bool
	Disabled bool
}

// ServiceURL returns the clickable address for a service: the Traefik FQDN
// when the service is HTTP(S) and a homelab domain is configured (the wired
// route), otherwise the direct scheme://host:port. Empty for tcp services.
func ServiceURL(svc db.Service, domain string) string {
	scheme := strings.ToLower(strings.TrimSpace(svc.Scheme))
	if scheme == "" {
		scheme = "http" // same default as the wiring package
	}
	isHTTP := scheme == "http" || scheme == "https"
	if !isHTTP {
		return ""
	}
	if domain != "" {
		if slug := wiring.Slug(svc.Name); slug != "" {
			// Wired routes are HTTPS-only (websecure entrypoint).
			return "https://" + slug + "." + domain
		}
	}
	return fmt.Sprintf("%s://%s:%d", scheme, svc.Host, svc.Port)
}

// BuildCards converts the registry into display cards. Live probe results
// (if any) override stored health data.
func BuildCards(services []db.Service, domain string, live map[int64]ProbeResult) []Card {
	cards := make([]Card, 0, len(services))
	for _, svc := range services {
		status := "unknown"
		latency := ""
		if p, ok := live[svc.ID]; ok {
			if p.Up {
				status = "up"
				latency = fmt.Sprintf("%dms", p.LatencyMs)
			} else {
				status = "down"
			}
		}
		cards = append(cards, Card{
			Name:     svc.Name,
			URL:      ServiceURL(svc, domain),
			Addr:     fmt.Sprintf("%s:%d", svc.Host, svc.Port),
			Status:   status,
			Latency:  latency,
			Scheme:   svc.Scheme,
			Notes:    svc.Notes,
			Tunnel:   svc.Tunnel,
			SSO:      svc.SSO,
			Disabled: !svc.Enabled,
		})
	}
	sort.Slice(cards, func(i, j int) bool {
		if cards[i].Disabled != cards[j].Disabled {
			return !cards[i].Disabled // enabled first
		}
		return strings.ToLower(cards[i].Name) < strings.ToLower(cards[j].Name)
	})
	return cards
}

// ProbeResult is one live TCP probe outcome.
type ProbeResult struct {
	Up        bool
	LatencyMs int64
}

// ProbeAll dials every enabled service's host:port in parallel and returns
// the results keyed by service ID. Bounded by probeTimeout per service.
func ProbeAll(services []db.Service) map[int64]ProbeResult {
	results := make(map[int64]ProbeResult, len(services))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, svc := range services {
		if !svc.Enabled {
			continue
		}
		wg.Add(1)
		go func(s db.Service) {
			defer wg.Done()
			addr := net.JoinHostPort(s.Host, fmt.Sprintf("%d", s.Port))
			start := time.Now()
			conn, err := net.DialTimeout("tcp", addr, probeTimeout)
			elapsed := time.Since(start).Milliseconds()
			mu.Lock()
			results[s.ID] = ProbeResult{Up: err == nil, LatencyMs: elapsed}
			mu.Unlock()
			if conn != nil {
				_ = conn.Close()
			}
		}(svc)
	}
	wg.Wait()
	return results
}

// Page is the template data for the index page.
type Page struct {
	Title       string
	Domain      string
	GeneratedAt string
	Cards       []Card
	UpCount     int
	TotalCount  int
}

// Render produces the standalone HTML index page.
func Render(title, domain string, cards []Card) (string, error) {
	up := 0
	total := 0
	for _, c := range cards {
		if c.Disabled {
			continue
		}
		total++
		if c.Status == "up" {
			up++
		}
	}
	page := Page{
		Title:       title,
		Domain:      domain,
		GeneratedAt: time.Now().Format("2006-01-02 15:04:05 MST"),
		Cards:       cards,
		UpCount:     up,
		TotalCount:  total,
	}
	var b strings.Builder
	if err := pageTemplate.Execute(&b, page); err != nil {
		return "", err
	}
	return b.String(), nil
}

// Server serves the live index page over HTTP, re-probing services on each
// cache expiry so the page always reflects what is currently running.
type Server struct {
	database *db.DB
	title    string
	domain   string

	// DNS setup page (/dns) and Apple profile (/dns/apple.mobileconfig).
	dnsHost   string                                    // DNS server host, from [technitium] url
	dohURL    string                                    // DNS-over-HTTPS endpoint, from [technitium] doh_url
	ingressIP string                                    // Traefik ingress IP, from [traefik] ingress_ip — DoH server address for the Apple profile
	rootPEM   func(ctx context.Context) ([]byte, error) // step-ca root for the profile

	mu        sync.Mutex
	cached    string
	cachedAt  time.Time
	cacheTTL  time.Duration
	probeFunc func([]db.Service) map[int64]ProbeResult
}

// NewServer builds a live index server over the local database.
func NewServer(database *db.DB, cfg *config.Config) *Server {
	title := "Homelab"
	domain := ""
	dnsHost := ""
	dohURL := ""
	ingressIP := ""
	var rootPEM func(ctx context.Context) ([]byte, error)
	if cfg != nil {
		if cfg.Homepage.Title != "" {
			title = cfg.Homepage.Title
		}
		domain = strings.TrimSpace(cfg.Globals.Domain)
		ingressIP = strings.TrimSpace(cfg.Traefik.IngressIP)
		if raw := strings.TrimSpace(cfg.Technitium.URL); raw != "" {
			if u, err := url.Parse(raw); err == nil {
				dnsHost = u.Hostname()
			}
		}
		dohURL = strings.TrimSpace(cfg.Technitium.DoHURL)
		if ca := api.NewStepCAClient(cfg.StepCA); ca != nil {
			rootPEM = ca.RootPEM
		}
	}
	return &Server{
		database:  database,
		title:     title,
		domain:    domain,
		dnsHost:   dnsHost,
		dohURL:    dohURL,
		ingressIP: ingressIP,
		rootPEM:   rootPEM,
		cacheTTL:  CacheTTL,
		probeFunc: ProbeAll,
	}
}

// RenderOnce builds the page immediately (used by --once and tests).
func (s *Server) RenderOnce() (string, error) {
	return s.render(time.Now())
}

func (s *Server) render(now time.Time) (string, error) {
	s.mu.Lock()
	if s.cached != "" && now.Sub(s.cachedAt) < s.cacheTTL {
		html := s.cached
		s.mu.Unlock()
		return html, nil
	}
	s.mu.Unlock()

	var services []db.Service
	var err error
	if s.database != nil {
		services, err = s.database.Services()
		if err != nil {
			return "", err
		}
	}
	live := s.probeFunc(services)
	cards := BuildCards(services, s.domain, live)
	html, err := Render(s.title, s.domain, cards)
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	s.cached, s.cachedAt = html, now
	s.mu.Unlock()
	return html, nil
}

// ServeHTTP implements http.Handler: "/" serves the index page, "/dns" the
// device DNS-setup page, and "/dns/apple.mobileconfig" the generated Apple
// encrypted-DNS profile.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/":
		html, err := s.render(time.Now())
		if err != nil {
			http.Error(w, "index error: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	case "/dns":
		s.serveDNSPage(w, r)
	case "/dns/apple.mobileconfig":
		s.serveAppleProfile(w, r)
	default:
		http.NotFound(w, r)
	}
}

var pageTemplate = template.Must(template.New("index").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="30">
<title>{{.Title}}</title>
<style>
  :root { color-scheme: dark; }
  * { box-sizing: border-box; }
  body { margin: 0; padding: 2rem; background: #11111b; color: #cdd6f4;
         font: 15px/1.5 -apple-system, "Segoe UI", Roboto, sans-serif; }
  header { max-width: 1100px; margin: 0 auto 1.5rem; }
  h1 { margin: 0 0 .25rem; font-size: 1.6rem; color: #f5f5ff; }
  .meta { color: #7f849c; font-size: .85rem; }
  .grid { max-width: 1100px; margin: 0 auto; display: grid; gap: .9rem;
          grid-template-columns: repeat(auto-fill, minmax(260px, 1fr)); }
  .card { display: block; background: #181825; border: 1px solid #313244;
          border-radius: 10px; padding: .9rem 1rem; text-decoration: none;
          color: inherit; transition: border-color .15s; }
  a.card:hover { border-color: #89b4fa; }
  .card.disabled { opacity: .45; }
  .name { font-weight: 600; color: #f5f5ff; display: flex; align-items: center; gap: .5rem; }
  .dot { width: .6rem; height: .6rem; border-radius: 50%; flex: none; }
  .up { background: #a6e3a1; } .down { background: #f38ba8; } .unknown { background: #7f849c; }
  .addr { color: #7f849c; font-size: .8rem; margin-top: .3rem; word-break: break-all; }
  .notes { color: #9399b2; font-size: .8rem; margin-top: .3rem; }
  .badges { margin-top: .45rem; display: flex; gap: .35rem; }
  .badge { font-size: .68rem; padding: .1rem .45rem; border-radius: 4px;
           background: #313244; color: #f9e2af; }
  .latency { color: #7f849c; font-size: .75rem; margin-left: auto; }
  footer { max-width: 1100px; margin: 1.5rem auto 0; color: #585b70; font-size: .75rem; }
</style>
</head>
<body>
<header>
  <h1>{{.Title}}</h1>
  <div class="meta">{{.UpCount}}/{{.TotalCount}} services up{{if .Domain}} · {{.Domain}}{{end}} · <a href="/dns" style="color:#89b4fa">DNS setup</a> · updated {{.GeneratedAt}} · refreshes every 30s</div>
</header>
<main class="grid">
{{range .Cards}}
  {{if .URL}}<a class="card{{if .Disabled}} disabled{{end}}" href="{{.URL}}">{{else}}<div class="card{{if .Disabled}} disabled{{end}}">{{end}}
    <div class="name"><span class="dot {{.Status}}"></span>{{.Name}}<span class="latency">{{.Latency}}</span></div>
    <div class="addr">{{if .URL}}{{.URL}}{{else}}{{.Addr}}{{end}}</div>
    {{if .Notes}}<div class="notes">{{.Notes}}</div>{{end}}
    {{if or .Tunnel .SSO}}<div class="badges">{{if .Tunnel}}<span class="badge">tunnel</span>{{end}}{{if .SSO}}<span class="badge">sso</span>{{end}}</div>{{end}}
  {{if .URL}}</a>{{else}}</div>{{end}}
{{end}}
</main>
<footer>Generated by argus from the live service inventory.</footer>
</body>
</html>
`))
