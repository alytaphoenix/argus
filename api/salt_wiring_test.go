package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// cleanupScript extracts the traefik-cleanup cmd.run script from the wiring
// state template and substitutes the Jinja placeholders with test values:
// traefik_dir becomes dir, and the keep-list becomes keep.
func cleanupScript(t *testing.T, dir, keep string) string {
	t.Helper()
	tmpl := WiringStateTemplate

	// Isolate the cleanup cmd.run block.
	start := strings.Index(tmpl, "traefik-cleanup:")
	if start < 0 {
		t.Fatal("template has no traefik-cleanup task")
	}
	block := tmpl[start:]
	nameIdx := strings.Index(block, "- name: |")
	if nameIdx < 0 {
		t.Fatal("cleanup task has no cmd script")
	}
	script := block[nameIdx+len("- name: |"):]
	// The script ends at the next "    - require:" line.
	if end := strings.Index(script, "\n    - require:"); end >= 0 {
		script = script[:end]
	}

	// Substitute Jinja placeholders.
	script = strings.ReplaceAll(script, "{{ traefik_dir }}", dir)
	keepRE := regexp.MustCompile(`keep="[^"]*"`)
	if !keepRE.MatchString(script) {
		t.Fatal("cleanup script has no keep= line")
	}
	script = keepRE.ReplaceAllString(script, `keep="`+keep+`"`)
	if strings.Contains(script, "{{") || strings.Contains(script, "{%") {
		t.Fatalf("unsubstituted Jinja left in cleanup script:\n%s", script)
	}
	return script
}

// TestCleanupPreservesHandwrittenRoutes runs the actual cleanup shell script
// from the template against a fixture directory: marked files that left the
// registry are removed, marked files still registered are kept, and
// hand-written files (no marker) are never touched — the hazard where a
// wiring apply deleted auth.yml/homepage.yml/dns.yml.
func TestCleanupPreservesHandwrittenRoutes(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	marked := "# argus-managed: service route — regenerated from the registry; do not edit\nhttp:\n"
	write("sonarr.yml", marked)      // registered, marked → keep
	write("old svc.yml", marked)     // unregistered, marked → delete
	write("auth.yml", "http:\n")     // hand-written → keep
	write("homepage.yml", "http:\n") // hand-written → keep
	write("dns.yml", "http:\n")      // hand-written → keep
	write("sso-auth.yml", marked)    // unregistered but SSO keep-listed → keep
	write("notes.txt", marked)       // not a .yml → ignore

	script := cleanupScript(t, dir, "sonarr sso-auth")
	cmd := exec.Command("sh", "-c", script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("cleanup script failed: %v\n%s\nscript:\n%s", err, out, script)
	}

	for _, want := range []string{"sonarr.yml", "auth.yml", "homepage.yml", "dns.yml", "sso-auth.yml", "notes.txt"} {
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Errorf("%s should have been kept: %v", want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "old svc.yml")); !os.IsNotExist(err) {
		t.Errorf("old svc.yml should have been removed (marked + unregistered)")
	}
}

// TestCleanupScriptKeepsSSOAuthOnlyWhenConfigured source-scans the template:
// the keep-list gains sso-auth only inside the sso_verify conditional.
func TestCleanupScriptKeepsSSOAuthOnlyWhenConfigured(t *testing.T) {
	tmpl := WiringStateTemplate
	want := `keep="{{ pillar.get('services', {}).keys() | join(' ') }}{% if sso_verify %} sso-auth{% endif %}"`
	if !strings.Contains(tmpl, want) {
		t.Errorf("cleanup keep-list missing conditional sso-auth entry:\nwant %q", want)
	}
}

// TestWiringFilesCarryMarker source-scans the template: every dynamic file
// the state writes (per-service routes and the SSO middleware) starts with
// the argus-managed marker that cleanup grep for.
func TestWiringFilesCarryMarker(t *testing.T) {
	tmpl := WiringStateTemplate
	if n := strings.Count(tmpl, WiringFileMarker); n < 3 {
		t.Errorf("template should reference the marker at least 3 times (2 file headers + cleanup grep), got %d", n)
	}
	for _, want := range []string{
		"# argus-managed: service route",
		"# argus-managed: SSO forward-auth middleware",
		`grep -q '^# argus-managed'`,
	} {
		if !strings.Contains(tmpl, want) {
			t.Errorf("WiringStateTemplate missing %q", want)
		}
	}
}
