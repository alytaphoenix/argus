package recipe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/stack"
)

const testStackTOML = `
name = "myrecipe"
description = "A shared test recipe"
target = "minion1"

[recipe]
author = "tester"
version = "1.0.0"
tags = ["test", "media"]

[[service]]
id = "app"
image = "example/app:1"
port = 8080
`

// fakeClient serves canned bodies by URL suffix.
func fakeClient(files map[string][]byte) *Client {
	return &Client{
		FetchGET: func(ctx context.Context, url, token string, maxBytes int64) ([]byte, error) {
			for suffix, body := range files {
				if strings.HasSuffix(url, suffix) {
					return body, nil
				}
			}
			return nil, fmt.Errorf("no fake file for %s", url)
		},
	}
}

func TestServerValidate(t *testing.T) {
	good := Server{Name: "local", URL: "https://recipes.example.com"}
	if err := good.Validate(); err != nil {
		t.Errorf("valid server: %v", err)
	}
	for _, bad := range []Server{
		{Name: "", URL: "https://x.example.com"},
		{Name: "a b", URL: "https://x.example.com"},
		{Name: "x", URL: "ftp://x.example.com"},
		{Name: "x", URL: "https://exa mple.com"},
		{Name: "x", URL: ""},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("server %+v should not validate", bad)
		}
	}
}

func TestServersFromConfig(t *testing.T) {
	servers, err := ServersFromConfig([]config.RecipeServerConfig{
		{Name: "local", URL: "http://192.168.0.10:8080"},
		{Name: "community", URL: "https://recipes.example.com", Token: "secret"},
	})
	if err != nil {
		t.Fatalf("ServersFromConfig: %v", err)
	}
	if len(servers) != 2 || servers[1].Token != "secret" {
		t.Errorf("servers = %+v", servers)
	}
	if _, err := ServersFromConfig([]config.RecipeServerConfig{
		{Name: "dup", URL: "http://a.example.com"},
		{Name: "dup", URL: "http://b.example.com"},
	}); err == nil {
		t.Error("duplicate server names should fail")
	}
	if _, err := ServersFromConfig([]config.RecipeServerConfig{{Name: "x", URL: "notaurl"}}); err == nil {
		t.Error("bad URL should fail")
	}
}

func TestFetchIndex(t *testing.T) {
	client := fakeClient(map[string][]byte{
		"index.json": []byte(`{"version":1,"name":"test","recipes":[{"name":"myrecipe","file":"myrecipe.toml","sha256":"` + strings.Repeat("a", 64) + `"}]}`),
	})
	idx, err := client.FetchIndex(context.Background(), Server{Name: "local", URL: "http://recipes.test"})
	if err != nil {
		t.Fatalf("FetchIndex: %v", err)
	}
	if idx.Name != "test" || len(idx.Recipes) != 1 {
		t.Errorf("index = %+v", idx)
	}
	// A short sha256 is rejected at index validation time.
	bad := fakeClient(map[string][]byte{
		"index.json": []byte(`{"version":1,"recipes":[{"name":"myrecipe","file":"myrecipe.toml","sha256":"abc"}]}`),
	})
	if _, err := bad.FetchIndex(context.Background(), Server{Name: "local", URL: "http://recipes.test"}); err == nil {
		t.Error("short sha256 should fail index validation")
	}
	// Path traversal in the file name is rejected.
	traversal := fakeClient(map[string][]byte{
		"index.json": []byte(`{"version":1,"recipes":[{"name":"evil","file":"../evil.toml"}]}`),
	})
	if _, err := traversal.FetchIndex(context.Background(), Server{Name: "local", URL: "http://recipes.test"}); err == nil {
		t.Error("path traversal in file name should fail index validation")
	}
}

func TestFetchRecipeVerifiesSHA256(t *testing.T) {
	body := []byte(testStackTOML)
	sum := sha256.Sum256(body)
	good := hex.EncodeToString(sum[:])
	client := fakeClient(map[string][]byte{"myrecipe.toml": body})
	server := Server{Name: "local", URL: "http://recipes.test"}

	def, err := client.FetchRecipe(context.Background(), server, Entry{Name: "myrecipe", File: "myrecipe.toml", SHA256: good})
	if err != nil {
		t.Fatalf("FetchRecipe with matching sha256: %v", err)
	}
	if def.Name != "myrecipe" || def.Recipe == nil || def.Recipe.Author != "tester" {
		t.Errorf("def = %+v", def)
	}

	// Tampered body must be refused.
	_, err = client.FetchRecipe(context.Background(), server, Entry{Name: "myrecipe", File: "myrecipe.toml", SHA256: strings.Repeat("0", 64)})
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Errorf("tampered recipe should fail with sha256 mismatch, got %v", err)
	}

	// Name mismatch between index entry and file must be refused.
	_, err = client.FetchRecipe(context.Background(), server, Entry{Name: "other", File: "myrecipe.toml"})
	if err == nil || !strings.Contains(err.Error(), "name mismatch") {
		t.Errorf("name mismatch should be refused, got %v", err)
	}
}

func TestInstallOverwriteProtection(t *testing.T) {
	dir := t.TempDir()
	def, err := stack.Decode(testStackTOML)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	path, err := Install(def, dir, false)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("installed file missing: %v", err)
	}
	if _, err := Install(def, dir, false); err == nil {
		t.Error("second install without force should fail")
	}
	if _, err := Install(def, dir, true); err != nil {
		t.Errorf("install with force: %v", err)
	}
	// The installed file loads as a valid stack.
	if _, err := stack.LoadFile(path); err != nil {
		t.Errorf("installed file does not load: %v", err)
	}
}

func TestPublishBuildsIndex(t *testing.T) {
	dir := t.TempDir()
	def, err := stack.Decode(testStackTOML)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if err := Publish(dir, def); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// The recipe file and index exist.
	if _, err := os.Stat(filepath.Join(dir, "myrecipe.toml")); err != nil {
		t.Fatalf("recipe file missing: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, IndexFile))
	if err != nil {
		t.Fatalf("index missing: %v", err)
	}
	if !strings.Contains(string(data), `"myrecipe"`) || !strings.Contains(string(data), `"sha256"`) {
		t.Errorf("index content:\n%s", data)
	}

	// The published file round-trips through the fetcher with its index entry.
	idx, err := BuildIndex(dir)
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}
	if len(idx.Recipes) != 1 {
		t.Fatalf("index recipes = %d", len(idx.Recipes))
	}
	entry := idx.Recipes[0]
	if entry.Author != "tester" || entry.Version != "1.0.0" || len(entry.Tags) != 2 {
		t.Errorf("entry metadata = %+v", entry)
	}
	client := fakeClient(map[string][]byte{"myrecipe.toml": mustRead(t, filepath.Join(dir, "myrecipe.toml"))})
	fetched, err := client.FetchRecipe(context.Background(), Server{Name: "local", URL: "http://recipes.test"}, entry)
	if err != nil {
		t.Fatalf("fetching the published recipe: %v", err)
	}
	if fetched.Name != "myrecipe" {
		t.Errorf("fetched name = %q", fetched.Name)
	}
}

func TestPublishWithoutMetadataGetsEmptyMeta(t *testing.T) {
	dir := t.TempDir()
	def := stack.Definition{
		Name: "plain", Target: "minion1",
		Services: []stack.Service{{ID: "app", Image: "example/app:1", Port: 8080}},
	}
	if err := Publish(dir, def.Normalized()); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	idx, err := BuildIndex(dir)
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}
	if len(idx.Recipes) != 1 || idx.Recipes[0].Name != "plain" {
		t.Errorf("index = %+v", idx)
	}
}

func TestBuildIndexPreservesServerName(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, IndexFile), []byte(`{"version":1,"name":"My Server","recipes":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	idx, err := BuildIndex(dir)
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}
	if idx.Name != "My Server" {
		t.Errorf("server name = %q, want preserved", idx.Name)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestScanDir(t *testing.T) {
	dir := t.TempDir()
	def, err := stack.Decode(testStackTOML)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if err := Publish(dir, def); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	// Drop a second recipe in without rebuilding the index: ScanDir must
	// still see it (fresh scan, not the stale index.json).
	other := strings.Replace(testStackTOML, `name = "myrecipe"`, `name = "other"`, 1)
	if err := os.WriteFile(filepath.Join(dir, "other.toml"), []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}
	idx, err := ScanDir(dir)
	if err != nil {
		t.Fatalf("ScanDir: %v", err)
	}
	if len(idx.Recipes) != 2 {
		t.Errorf("ScanDir found %d recipes, want 2 (fresh scan)", len(idx.Recipes))
	}
	for _, e := range idx.Recipes {
		if len(e.SHA256) != 64 {
			t.Errorf("entry %q has no sha256", e.Name)
		}
	}
	// A broken file fails the scan rather than being silently skipped.
	if err := os.WriteFile(filepath.Join(dir, "broken.toml"), []byte("not toml [[["), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ScanDir(dir); err == nil {
		t.Error("scan with a broken recipe file should fail")
	}
}

func TestFetchDirRecipe(t *testing.T) {
	dir := t.TempDir()
	def, err := stack.Decode(testStackTOML)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if err := Publish(dir, def); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	idx, err := ScanDir(dir)
	if err != nil {
		t.Fatalf("ScanDir: %v", err)
	}
	entry := idx.Recipes[0]

	fetched, err := FetchDirRecipe(dir, entry)
	if err != nil {
		t.Fatalf("FetchDirRecipe: %v", err)
	}
	if fetched.Name != "myrecipe" || fetched.Recipe == nil {
		t.Errorf("fetched = %+v", fetched)
	}

	// Tamper with the file after the scan: the digest no longer matches.
	if err := os.WriteFile(filepath.Join(dir, entry.File), []byte(testStackTOML+"\n# tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := FetchDirRecipe(dir, entry); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Errorf("tampered dir recipe should fail verification, got %v", err)
	}
}

func TestExpandHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	if got := ExpandHome("~/recipes"); got != filepath.Join(home, "recipes") {
		t.Errorf("ExpandHome(~/recipes) = %q", got)
	}
	if got := ExpandHome("~"); got != home {
		t.Errorf("ExpandHome(~) = %q", got)
	}
	if got := ExpandHome("/abs/path"); got != "/abs/path" {
		t.Errorf("ExpandHome(/abs/path) = %q", got)
	}
	if got := ExpandHome("  /spaced  "); got != "/spaced" {
		t.Errorf("ExpandHome should trim space, got %q", got)
	}
}
