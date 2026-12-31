// Package dnsprofile renders Apple configuration profiles (.mobileconfig)
// that install the homelab DNS on iPhones and iPads in one tap.
//
// iOS cannot set plain DNS servers from a profile — only encrypted DNS
// (DNS-over-HTTPS) can be installed this way, via the
// com.apple.dnsSettings.managed payload (iOS 14+). The rendered profile
// bundles two payloads: the encrypted-DNS settings pointing at the homelab
// DoH endpoint, and the step-ca root certificate (com.apple.security.root)
// so the device trusts the DoH server's certificate. Installing the profile
// is the only step the user takes; everything else is generated here.
package dnsprofile

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"strings"

	"crypto/x509"
)

// Params describes one Apple DNS profile to render.
type Params struct {
	DisplayName string // profile name shown in Settings; defaults to "Homelab DNS"
	Identifier  string // reverse-DNS identifier base, e.g. "argus.dns.example.com"
	Description string // optional profile description
	DoHURL      string // DNS-over-HTTPS endpoint, e.g. https://dns.example.com/dns-query
	// ServerAddresses are the IPs of the DoH server (e.g. the Traefik ingress).
	// iOS connects to these directly with the ServerURL hostname for TLS SNI,
	// so the device does not need to resolve the DoH hostname beforehand.
	// Optional: omit and iOS resolves the ServerURL hostname itself.
	ServerAddresses []string
	RootPEM         []byte // CA root certificate in PEM form (embedded for trust)
	RootName        string // display name for the root payload; defaults to "Homelab Root CA"
}

// RenderApple renders a signed-less (unsigned) .mobileconfig plist. Unsigned
// profiles install with an iOS warning, which is acceptable for a homelab.
func RenderApple(p Params) ([]byte, error) {
	doh := strings.TrimSpace(p.DoHURL)
	if doh == "" {
		return nil, fmt.Errorf("dnsprofile: DoH URL is required")
	}
	if !strings.HasPrefix(doh, "https://") {
		return nil, fmt.Errorf("dnsprofile: DoH URL %q must use https://", doh)
	}
	if strings.ContainsAny(doh, " \t\r\n\"'") {
		return nil, fmt.Errorf("dnsprofile: DoH URL %q contains invalid characters", doh)
	}
	ident := strings.TrimSpace(p.Identifier)
	if ident == "" {
		return nil, fmt.Errorf("dnsprofile: identifier is required")
	}
	for _, r := range ident {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-'
		if !ok {
			return nil, fmt.Errorf("dnsprofile: identifier %q must be reverse-DNS tokens (letters, digits, dots, dashes)", ident)
		}
	}
	block, _ := pem.Decode(p.RootPEM)
	if block == nil {
		return nil, fmt.Errorf("dnsprofile: root certificate is not valid PEM")
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return nil, fmt.Errorf("dnsprofile: root certificate: %w", err)
	}

	name := strings.TrimSpace(p.DisplayName)
	if name == "" {
		name = "Homelab DNS"
	}
	rootName := strings.TrimSpace(p.RootName)
	if rootName == "" {
		rootName = "Homelab Root CA"
	}

	uuidDNS, err := newUUID()
	if err != nil {
		return nil, err
	}
	uuidRoot, err := newUUID()
	if err != nil {
		return nil, err
	}
	uuidTop, err := newUUID()
	if err != nil {
		return nil, err
	}

	der64 := base64.StdEncoding.EncodeToString(block.Bytes)
	var derWrapped strings.Builder
	for len(der64) > 0 {
		n := 76
		if len(der64) < n {
			n = len(der64)
		}
		derWrapped.WriteString(der64[:n] + "\n")
		der64 = der64[n:]
	}

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n")
	b.WriteString(`<dict>` + "\n")
	b.WriteString(`	<key>PayloadContent</key>` + "\n")
	b.WriteString(`	<array>` + "\n")

	// Encrypted DNS payload (DNS-over-HTTPS). Key names follow Apple's DNS
	// settings payload spec (com.apple.dnsSettings.managed): the dict key is
	// "DNSSettings" (capital S) with DNSProtocol/ServerAddresses/ServerURL —
	// iOS rejects the profile as "missing DNSSettings" otherwise.
	b.WriteString(`		<dict>` + "\n")
	b.WriteString(`			<key>DNSSettings</key>` + "\n")
	b.WriteString(`			<dict>` + "\n")
	b.WriteString(`				<key>DNSProtocol</key>` + "\n")
	b.WriteString(`				<string>HTTPS</string>` + "\n")
	if len(p.ServerAddresses) > 0 {
		b.WriteString(`				<key>ServerAddresses</key>` + "\n")
		b.WriteString(`				<array>` + "\n")
		for _, addr := range p.ServerAddresses {
			if strings.TrimSpace(addr) == "" {
				continue
			}
			b.WriteString(`					<string>` + xmlEscape(strings.TrimSpace(addr)) + `</string>` + "\n")
		}
		b.WriteString(`				</array>` + "\n")
	}
	b.WriteString(`				<key>ServerURL</key>` + "\n")
	b.WriteString(`				<string>` + xmlEscape(doh) + `</string>` + "\n")
	b.WriteString(`			</dict>` + "\n")
	b.WriteString(`			<key>PayloadDisplayName</key>` + "\n")
	b.WriteString(`			<string>Encrypted DNS</string>` + "\n")
	b.WriteString(`			<key>PayloadIdentifier</key>` + "\n")
	b.WriteString(`			<string>` + xmlEscape(ident+".encrypted-dns") + `</string>` + "\n")
	b.WriteString(`			<key>PayloadType</key>` + "\n")
	b.WriteString(`			<string>com.apple.dnsSettings.managed</string>` + "\n")
	b.WriteString(`			<key>PayloadUUID</key>` + "\n")
	b.WriteString(`			<string>` + uuidDNS + `</string>` + "\n")
	b.WriteString(`			<key>PayloadVersion</key>` + "\n")
	b.WriteString(`			<integer>1</integer>` + "\n")
	b.WriteString(`			<key>ProhibitDisablement</key>` + "\n")
	b.WriteString(`			<false/>` + "\n")
	b.WriteString(`		</dict>` + "\n")

	// Root CA payload so the device trusts the DoH server certificate.
	b.WriteString(`		<dict>` + "\n")
	b.WriteString(`			<key>PayloadContent</key>` + "\n")
	b.WriteString(`			<data>` + "\n" + derWrapped.String() + `</data>` + "\n")
	b.WriteString(`			<key>PayloadDisplayName</key>` + "\n")
	b.WriteString(`			<string>` + xmlEscape(rootName) + `</string>` + "\n")
	b.WriteString(`			<key>PayloadIdentifier</key>` + "\n")
	b.WriteString(`			<string>` + xmlEscape(ident+".root-ca") + `</string>` + "\n")
	b.WriteString(`			<key>PayloadType</key>` + "\n")
	b.WriteString(`			<string>com.apple.security.root</string>` + "\n")
	b.WriteString(`			<key>PayloadUUID</key>` + "\n")
	b.WriteString(`			<string>` + uuidRoot + `</string>` + "\n")
	b.WriteString(`			<key>PayloadVersion</key>` + "\n")
	b.WriteString(`			<integer>1</integer>` + "\n")
	b.WriteString(`		</dict>` + "\n")

	b.WriteString(`	</array>` + "\n")
	if desc := strings.TrimSpace(p.Description); desc != "" {
		b.WriteString(`	<key>PayloadDescription</key>` + "\n")
		b.WriteString(`	<string>` + xmlEscape(desc) + `</string>` + "\n")
	}
	b.WriteString(`	<key>PayloadDisplayName</key>` + "\n")
	b.WriteString(`	<string>` + xmlEscape(name) + `</string>` + "\n")
	b.WriteString(`	<key>PayloadIdentifier</key>` + "\n")
	b.WriteString(`	<string>` + xmlEscape(ident) + `</string>` + "\n")
	b.WriteString(`	<key>PayloadRemovalDisallowed</key>` + "\n")
	b.WriteString(`	<false/>` + "\n")
	b.WriteString(`	<key>PayloadScope</key>` + "\n")
	b.WriteString(`	<string>System</string>` + "\n")
	b.WriteString(`	<key>PayloadType</key>` + "\n")
	b.WriteString(`	<string>Configuration</string>` + "\n")
	b.WriteString(`	<key>PayloadUUID</key>` + "\n")
	b.WriteString(`	<string>` + uuidTop + `</string>` + "\n")
	b.WriteString(`	<key>PayloadVersion</key>` + "\n")
	b.WriteString(`	<integer>1</integer>` + "\n")
	b.WriteString(`</dict>` + "\n")
	b.WriteString(`</plist>` + "\n")
	return []byte(b.String()), nil
}

// newUUID returns a random RFC 4122 version-4 UUID in lower-case hex form.
func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("dnsprofile: uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 1
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// xmlEscape escapes a string for XML text content.
func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
