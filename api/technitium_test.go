package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alytaphoenix/argus/config"
)

// Technitium v15.6+ rejects /api/zones/records/get without a domain
// parameter ("Parameter 'domain' missing"). Records must always send one;
// an empty domain means "whole zone", which the web console requests as
// domain=<zone>&listZone=true.
func TestTechnitiumRecordsAlwaysSendsDomain(t *testing.T) {
	var gotZone, gotDomain, gotListZone string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotZone = r.URL.Query().Get("zone")
		gotDomain = r.URL.Query().Get("domain")
		gotListZone = r.URL.Query().Get("listZone")
		if gotDomain == "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{
				"status": "error", "errorMessage": "Parameter 'domain' missing.",
			})
			return
		}
		json.NewEncoder(w).Encode(map[string]interface{}{
			"response": map[string]interface{}{
				"records": []map[string]interface{}{
					{"name": "phoenix.arpa", "type": "A", "ttl": 300,
						"rData": map[string]string{"ipAddress": "192.168.0.42"}},
				},
			},
			"status": "ok",
		})
	}))
	defer srv.Close()

	c := NewTechnitiumClient(config.TechnitiumConfig{URL: srv.URL, Token: "tok"})

	// Empty domain (the TUI and MCP server call it this way) must default to
	// the zone name so the request succeeds.
	recs, err := c.Records(context.Background(), "phoenix.arpa", "")
	if err != nil {
		t.Fatalf("Records with empty domain: %v", err)
	}
	if gotZone != "phoenix.arpa" {
		t.Errorf("zone param = %q, want phoenix.arpa", gotZone)
	}
	if gotDomain != "phoenix.arpa" {
		t.Errorf("domain param = %q, want phoenix.arpa (zone default)", gotDomain)
	}
	if gotListZone != "true" {
		t.Errorf("listZone param = %q, want true for whole-zone listing", gotListZone)
	}
	if len(recs) != 1 || recs[0].Name != "phoenix.arpa" {
		t.Errorf("records = %+v, want one phoenix.arpa record", recs)
	}

	// An explicit domain must be passed through unchanged, without listZone.
	if _, err := c.Records(context.Background(), "phoenix.arpa", "dns.phoenix.arpa"); err != nil {
		t.Fatalf("Records with explicit domain: %v", err)
	}
	if gotDomain != "dns.phoenix.arpa" {
		t.Errorf("domain param = %q, want dns.phoenix.arpa", gotDomain)
	}
	if gotListZone != "" {
		t.Errorf("listZone param = %q, want empty for explicit domain", gotListZone)
	}
}
