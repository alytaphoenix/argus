package dnsprofile

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"encoding/xml"
	"math/big"
	"strings"
	"testing"
	"time"
)

// testRootPEM generates a self-signed root certificate for tests.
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

func validParams(t *testing.T) Params {
	t.Helper()
	return Params{
		DisplayName:     "Homelab DNS",
		Identifier:      "argus.dns.example.com",
		DoHURL:          "https://dns.example.com/dns-query",
		ServerAddresses: []string{"192.0.2.1"},
		RootPEM:         testRootPEM(t),
	}
}

func TestRenderAppleValidPlist(t *testing.T) {
	out, err := RenderApple(validParams(t))
	if err != nil {
		t.Fatalf("RenderApple: %v", err)
	}
	// The output must be well-formed XML.
	var v any
	if err := xml.Unmarshal(out, &v); err != nil {
		t.Fatalf("output is not valid XML: %v", err)
	}
	s := string(out)
	for _, want := range []string{
		`<plist version="1.0">`,
		`com.apple.dnsSettings.managed`,
		`com.apple.security.root`,
		`https://dns.example.com/dns-query`,
		`argus.dns.example.com.encrypted-dns`,
		`argus.dns.example.com.root-ca`,
		`<string>Homelab DNS</string>`,
		`PayloadType`,
		`PayloadUUID`,
		// Apple DNS settings payload spec keys (iOS rejects the profile as
		// "missing DNSSettings" if these are wrong).
		`<key>DNSSettings</key>`,
		`<key>DNSProtocol</key>`,
		`<string>HTTPS</string>`,
		`<key>ServerAddresses</key>`,
		`<string>192.0.2.1</string>`,
		`<key>ServerURL</key>`,
		`<key>PayloadScope</key>`,
		`<string>System</string>`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("output missing %q", want)
		}
	}
	for _, bad := range []string{"<key>DNSettings</key>", "DNSServerAddresses", "DNSOverHTTPS"} {
		if strings.Contains(s, bad) {
			t.Errorf("output contains invalid key %q", bad)
		}
	}
	// Three UUIDs (DNS payload, root payload, top-level), all distinct.
	uuidCount := strings.Count(s, "<key>PayloadUUID</key>")
	if uuidCount != 3 {
		t.Errorf("PayloadUUID count = %d, want 3", uuidCount)
	}
}

func TestRenderAppleEmbedsRootDER(t *testing.T) {
	p := validParams(t)
	out, err := RenderApple(p)
	if err != nil {
		t.Fatalf("RenderApple: %v", err)
	}
	block, _ := pem.Decode(p.RootPEM)
	want := base64.StdEncoding.EncodeToString(block.Bytes)
	// The data element wraps base64 at 76 columns; strip whitespace to compare.
	s := string(out)
	start := strings.Index(s, "<data>")
	end := strings.Index(s, "</data>")
	if start < 0 || end < 0 {
		t.Fatal("no <data> element found")
	}
	got := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r == ' ' {
			return -1
		}
		return r
	}, s[start+len("<data>"):end])
	if got != want {
		t.Errorf("embedded root DER mismatch:\ngot  %s\nwant %s", got[:80], want[:80])
	}
}

func TestRenderAppleEscapesXML(t *testing.T) {
	p := validParams(t)
	p.DisplayName = `Homelab <DNS> & "Friends"`
	out, err := RenderApple(p)
	if err != nil {
		t.Fatalf("RenderApple: %v", err)
	}
	s := string(out)
	if strings.Contains(s, "<DNS>") {
		t.Error("display name was not XML-escaped")
	}
	if !strings.Contains(s, "Homelab &lt;DNS&gt; &amp; &#34;Friends&#34;") &&
		!strings.Contains(s, "Homelab &lt;DNS&gt; &amp; &#34;Friends&#34;") {
		// encoding/xml escapes quotes as &#34; in text content
		if !strings.Contains(s, "&lt;DNS&gt;") {
			t.Errorf("escaped name not found in output")
		}
	}
	if err := xml.Unmarshal(out, &struct{}{}); err != nil {
		t.Errorf("escaped output is not valid XML: %v", err)
	}
}

func TestRenderAppleValidation(t *testing.T) {
	p := validParams(t)

	bad := p
	bad.DoHURL = ""
	if _, err := RenderApple(bad); err == nil {
		t.Error("empty DoH URL should fail")
	}
	bad = p
	bad.DoHURL = "http://dns.example.com/dns-query"
	if _, err := RenderApple(bad); err == nil {
		t.Error("non-https DoH URL should fail")
	}
	bad = p
	bad.DoHURL = "https://dns.example.com/dns query"
	if _, err := RenderApple(bad); err == nil {
		t.Error("DoH URL with spaces should fail")
	}
	bad = p
	bad.Identifier = ""
	if _, err := RenderApple(bad); err == nil {
		t.Error("empty identifier should fail")
	}
	bad = p
	bad.Identifier = "bad identifier!"
	if _, err := RenderApple(bad); err == nil {
		t.Error("invalid identifier should fail")
	}
	bad = p
	bad.RootPEM = []byte("not a pem")
	if _, err := RenderApple(bad); err == nil {
		t.Error("invalid root PEM should fail")
	}
	bad = p
	bad.RootPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("garbage")})
	if _, err := RenderApple(bad); err == nil {
		t.Error("unparseable root cert should fail")
	}
}

func TestRenderAppleDefaults(t *testing.T) {
	p := validParams(t)
	p.DisplayName = ""
	p.RootName = ""
	out, err := RenderApple(p)
	if err != nil {
		t.Fatalf("RenderApple: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "<string>Homelab DNS</string>") {
		t.Error("default display name missing")
	}
	if !strings.Contains(s, "<string>Homelab Root CA</string>") {
		t.Error("default root name missing")
	}
}

func TestNewUUIDFormat(t *testing.T) {
	u1, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	u2, _ := newUUID()
	if u1 == u2 {
		t.Error("UUIDs should be unique")
	}
	parts := strings.Split(u1, "-")
	if len(parts) != 5 || len(parts[0]) != 8 || len(parts[4]) != 12 {
		t.Errorf("UUID %q has wrong format", u1)
	}
	if parts[2][0] != '4' {
		t.Errorf("UUID %q is not version 4", u1)
	}
}
