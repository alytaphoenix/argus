package homepage

import (
	"context"
	"encoding/base64"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/alytaphoenix/argus/dnsprofile"
	qrcode "github.com/skip2/go-qrcode"
)

// dnsPageData feeds the /dns template.
type dnsPageData struct {
	Title         string
	Host          string // DNS server host (port 53)
	Domain        string
	DoHConfigured bool
	ProfileURL    string
	// QRDataURI is a template.URL because html/template's URL filter rejects
	// the data: scheme; the value is a PNG data URI we generate ourselves
	// from the profile URL, so marking it trusted is safe.
	QRDataURI template.URL // PNG data URI of the QR code for ProfileURL
}

// requestScheme returns the scheme the client used, honoring the usual
// reverse-proxy header so absolute URLs (QR code, profile link) work behind
// Traefik or another TLS-terminating proxy.
func requestScheme(r *http.Request) string {
	if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto == "https" || proto == "http" {
		return proto
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

// dnsIdentifier builds the reverse-DNS profile identifier from the domain,
// sanitized to what dnsprofile accepts.
func (s *Server) dnsIdentifier() string {
	domain := strings.ToLower(strings.TrimSpace(s.domain))
	var b strings.Builder
	lastDash := false
	for _, r := range domain {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-'
		if !ok {
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
			continue
		}
		b.WriteRune(r)
		lastDash = false
	}
	d := strings.Trim(b.String(), ".-")
	if d == "" {
		d = "local"
	}
	return "argus.dns." + d
}

// serveDNSPage renders the "connect your device" page: the DNS server
// address, one-tap Apple profile install (when DoH is configured) with a QR
// code, and manual per-platform instructions.
func (s *Server) serveDNSPage(w http.ResponseWriter, r *http.Request) {
	profileURL := requestScheme(r) + "://" + r.Host + "/dns/apple.mobileconfig"
	data := dnsPageData{
		Title:         s.title,
		Host:          s.dnsHost,
		Domain:        s.domain,
		DoHConfigured: s.dohURL != "" && s.rootPEM != nil,
		ProfileURL:    profileURL,
	}
	if data.DoHConfigured {
		if png, err := qrcode.Encode(profileURL, qrcode.Medium, 256); err == nil {
			data.QRDataURI = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(png))
		}
	}
	var b strings.Builder
	if err := dnsPageTemplate.Execute(&b, data); err != nil {
		http.Error(w, "dns page error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

// serveAppleProfile generates and serves the .mobileconfig profile that
// installs encrypted DNS (DoH) plus the homelab root CA on iPhones/iPads.
func (s *Server) serveAppleProfile(w http.ResponseWriter, r *http.Request) {
	if s.dohURL == "" {
		http.Error(w, "encrypted DNS is not configured — set [technitium] doh_url in config.toml", http.StatusNotFound)
		return
	}
	if s.rootPEM == nil {
		http.Error(w, "step-ca is not configured — set [stepca] url so the root CA can be embedded", http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	rootPEM, err := s.rootPEM(ctx)
	if err != nil {
		http.Error(w, "root certificate unavailable: "+err.Error(), http.StatusBadGateway)
		return
	}
	host := s.dnsHost
	if host == "" {
		host = "dns server"
	}
	var serverAddrs []string
	if s.ingressIP != "" {
		serverAddrs = []string{s.ingressIP}
	}
	out, err := dnsprofile.RenderApple(dnsprofile.Params{
		DisplayName:     s.title + " DNS",
		Identifier:      s.dnsIdentifier(),
		Description:     "Encrypted DNS for " + s.title + ". DNS server: " + host + " (port 53).",
		DoHURL:          s.dohURL,
		ServerAddresses: serverAddrs,
		RootPEM:         rootPEM,
		RootName:        s.title + " Root CA",
	})
	if err != nil {
		http.Error(w, "profile error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	// Content-Type only: iOS Safari treats Content-Disposition: attachment as
	// a plain file download (saved to Files) and never shows the
	// "Profile Downloaded" install prompt, so the header must stay unset.
	w.Header().Set("Content-Type", "application/x-apple-aspen-config")
	_, _ = w.Write(out)
}

var dnsPageTemplate = template.Must(template.New("dns").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>DNS setup — {{.Title}}</title>
<style>
  :root { color-scheme: dark; }
  * { box-sizing: border-box; }
  body { margin: 0; padding: 2rem; background: #11111b; color: #cdd6f4;
         font: 15px/1.6 -apple-system, "Segoe UI", Roboto, sans-serif; }
  header, main { max-width: 720px; margin: 0 auto; }
  header { margin-bottom: 1.5rem; }
  h1 { margin: 0 0 .25rem; font-size: 1.6rem; color: #f5f5ff; }
  h2 { margin: 0 0 .5rem; font-size: 1.1rem; color: #f5f5ff; }
  .meta { color: #7f849c; font-size: .85rem; }
  a { color: #89b4fa; }
  .card { background: #181825; border: 1px solid #313244; border-radius: 10px;
          padding: 1rem 1.2rem; margin-bottom: 1rem; }
  .button { display: inline-block; background: #89b4fa; color: #11111b; font-weight: 600;
            padding: .7rem 1.2rem; border-radius: 8px; text-decoration: none; margin: .4rem 0; }
  .qr { display: block; margin: .8rem 0; width: 220px; height: 220px;
        background: #fff; padding: 8px; border-radius: 8px; }
  code { background: #313244; padding: .1rem .35rem; border-radius: 4px; font-size: .9em; }
  ol { padding-left: 1.2rem; } li { margin-bottom: .5rem; }
  strong { color: #f5f5ff; }
</style>
</head>
<body>
<header>
  <h1>Connect to {{.Title}} DNS</h1>
  <div class="meta">DNS server: <strong>{{if .Host}}{{.Host}}{{else}}not configured{{end}}</strong> (port 53){{if .Domain}} · {{.Domain}}{{end}} · <a href="/">← all services</a></div>
</header>
<main>
{{if .Host}}
{{if .DoHConfigured}}
<section class="card">
  <h2>iPhone / iPad — one tap</h2>
  <p>Install the encrypted-DNS profile. It sets up DNS-over-HTTPS and trusts the homelab CA automatically — no typing addresses.</p>
  <p><a class="button" href="{{.ProfileURL}}">Install DNS profile</a></p>
  <p class="meta">Then open <strong>Settings → Profile Downloaded → Install</strong>. On another Apple device, scan this code with the Camera app:</p>
  {{if .QRDataURI}}<img class="qr" src="{{.QRDataURI}}" alt="QR code linking to the DNS profile">{{end}}
  <p class="meta">Profile link: <a href="{{.ProfileURL}}">{{.ProfileURL}}</a></p>
</section>
{{else}}
<section class="card">
  <h2>iPhone / iPad</h2>
  <p class="meta">One-tap encrypted DNS is not enabled yet (set <code>[technitium] doh_url</code> and <code>[stepca] url</code> in config.toml). Manual setup:</p>
  <ol>
    <li>Open <strong>Settings → Wi-Fi</strong> and tap the <strong>ⓘ</strong> next to your network.</li>
    <li>Tap <strong>Configure DNS → Manual</strong>.</li>
    <li>Remove existing servers, then <strong>Add Server</strong> → <code>{{.Host}}</code> → Save.</li>
  </ol>
</section>
{{end}}
<section class="card">
  <h2>Any device — manual setup</h2>
  <ol>
    <li><strong>iPhone / iPad:</strong> Settings → Wi-Fi → ⓘ → Configure DNS → Manual → Add Server → <code>{{.Host}}</code></li>
    <li><strong>Android:</strong> Settings → Wi-Fi → your network → Advanced → IP settings: Static → DNS 1: <code>{{.Host}}</code></li>
    <li><strong>Windows:</strong> Settings → Network &amp; internet → Wi-Fi → your network → DNS server assignment: Manual → <code>{{.Host}}</code></li>
    <li><strong>macOS:</strong> System Settings → Wi-Fi → Details… → DNS → + → <code>{{.Host}}</code></li>
    <li><strong>Linux:</strong> add <code>nameserver {{.Host}}</code> to <code>/etc/resolv.conf</code>, or set it in NetworkManager.</li>
  </ol>
  <p class="meta">Easiest of all: set <code>{{.Host}}</code> as the DNS server in your router's DHCP settings — every device then configures itself, nothing to install.</p>
</section>
{{else}}
<section class="card">
  <h2>DNS not configured</h2>
  <p>Set <code>[technitium] url</code> in config.toml to the Technitium DNS server (e.g. <code>http://192.168.0.53:5380</code>) and reload this page.</p>
</section>
{{end}}
</main>
</body>
</html>`))
