// Package recipe implements shareable stack recipes: full stack definitions
// with a [recipe] metadata block, published on plain static HTTP(S) servers.
//
// A recipe server is any web server hosting two kinds of files at its base
// URL: index.json (the catalog) and one .toml file per recipe. argus fetches
// the index, verifies each recipe's sha256 against the index entry, and
// installs the file into the local stacks directory, where it behaves like
// any other stack. Publishing works the other way: `argus recipe publish`
// writes the recipe file and rebuilds index.json in a local directory that
// you then serve or sync to a server (rsync, nginx, Caddy, GitHub Pages, …).
package recipe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/stack"
)

// IndexFile is the catalog file name every recipe server hosts at its base.
const IndexFile = "index.json"

// MaxIndexBytes and MaxRecipeBytes bound what argus will download.
const (
	MaxIndexBytes  = 1 << 20 // 1 MiB
	MaxRecipeBytes = 256 << 10
)

// Index is the catalog a recipe server publishes at <base>/index.json.
type Index struct {
	Version int     `json:"version"`
	Name    string  `json:"name"` // human-readable server name
	Recipes []Entry `json:"recipes"`
}

// Entry is one recipe in a server index.
type Entry struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Author      string   `json:"author"`
	Version     string   `json:"version"`
	App         string   `json:"app"`
	Tags        []string `json:"tags"`
	Notes       string   `json:"notes"`
	File        string   `json:"file"`   // file name relative to the server base
	SHA256      string   `json:"sha256"` // hex digest of the file; verified on fetch
}

// Server is one configured recipe source.
type Server struct {
	Name  string
	URL   string
	Token string // optional bearer token
}

// Validate checks a configured server before any request is made.
func (s Server) Validate() error {
	if s.Name == "" {
		return fmt.Errorf("recipe server: name is required")
	}
	if strings.ContainsAny(s.Name, " \t\r\n") {
		return fmt.Errorf("recipe server %q: name must not contain whitespace", s.Name)
	}
	u := strings.TrimSpace(s.URL)
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return fmt.Errorf("recipe server %q: url must start with http:// or https://", s.Name)
	}
	if strings.ContainsAny(u, " \t\r\n") {
		return fmt.Errorf("recipe server %q: url must not contain whitespace", s.Name)
	}
	return nil
}

// ServersFromConfig converts the [recipes] config section into validated
// servers. Duplicate names are an error.
func ServersFromConfig(configured []config.RecipeServerConfig) ([]Server, error) {
	var out []Server
	seen := map[string]bool{}
	for _, s := range configured {
		server := Server{
			Name:  strings.TrimSpace(s.Name),
			URL:   strings.TrimSpace(s.URL),
			Token: s.Token,
		}
		if err := server.Validate(); err != nil {
			return nil, err
		}
		if seen[server.Name] {
			return nil, fmt.Errorf("duplicate recipe server name %q", server.Name)
		}
		seen[server.Name] = true
		out = append(out, server)
	}
	return out, nil
}

// base returns the server URL without a trailing slash.
func (s Server) base() string { return strings.TrimRight(strings.TrimSpace(s.URL), "/") }

// Client fetches recipe indexes and files over HTTP(S).
type Client struct {
	Timeout time.Duration
	// FetchGET overrides the HTTP GET, mostly for tests. It receives the
	// full URL, the bearer token (may be empty), and the maximum number of
	// bytes to read, and returns the body.
	FetchGET func(ctx context.Context, url, token string, maxBytes int64) ([]byte, error)
}

// NewClient returns a Client that fetches over real HTTP(S).
func NewClient() *Client {
	c := &Client{Timeout: 15 * time.Second}
	c.FetchGET = c.httpGet
	return c
}

func (c *Client) httpGet(ctx context.Context, rawURL, token string, maxBytes int64) ([]byte, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", rawURL, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("GET %s: response exceeds %d bytes", rawURL, maxBytes)
	}
	return body, nil
}

// FetchIndex downloads and validates a server's index.json.
func (c *Client) FetchIndex(ctx context.Context, server Server) (*Index, error) {
	if err := server.Validate(); err != nil {
		return nil, err
	}
	body, err := c.FetchGET(ctx, server.base()+"/"+IndexFile, server.Token, MaxIndexBytes)
	if err != nil {
		return nil, fmt.Errorf("recipe server %q: %w", server.Name, err)
	}
	var index Index
	if err := json.Unmarshal(body, &index); err != nil {
		return nil, fmt.Errorf("recipe server %q: invalid %s: %w", server.Name, IndexFile, err)
	}
	for i, entry := range index.Recipes {
		if err := entry.Validate(); err != nil {
			return nil, fmt.Errorf("recipe server %q: entry %d: %w", server.Name, i, err)
		}
	}
	return &index, nil
}

// Validate checks one index entry before argus trusts it.
func (e Entry) Validate() error {
	if e.Name == "" || strings.ContainsAny(e.Name, " \t\r\n/\\") {
		return fmt.Errorf("recipe name %q must be a single path-free token", e.Name)
	}
	if e.File == "" || e.File != filepath.Base(e.File) || !strings.HasSuffix(e.File, ".toml") {
		return fmt.Errorf("recipe %q: file %q must be a bare .toml file name", e.Name, e.File)
	}
	if e.SHA256 != "" {
		if len(e.SHA256) != 64 {
			return fmt.Errorf("recipe %q: sha256 must be 64 hex characters", e.Name)
		}
		if _, err := hex.DecodeString(e.SHA256); err != nil {
			return fmt.Errorf("recipe %q: sha256 is not hex: %w", e.Name, err)
		}
	}
	return nil
}

// FetchRecipe downloads one recipe file, verifies its sha256 against the
// index entry when present, and decodes it as a stack definition.
func (c *Client) FetchRecipe(ctx context.Context, server Server, entry Entry) (stack.Definition, error) {
	if err := entry.Validate(); err != nil {
		return stack.Definition{}, err
	}
	body, err := c.FetchGET(ctx, server.base()+"/"+entry.File, server.Token, MaxRecipeBytes)
	if err != nil {
		return stack.Definition{}, fmt.Errorf("recipe %q: %w", entry.Name, err)
	}
	return decodeRecipe(body, entry)
}

// FetchDirRecipe reads one recipe file from a local recipe repository
// directory, verifies it against the entry a fresh ScanDir produced, and
// decodes it. Local reads cannot be tampered with in transit, but the same
// checks apply so a dir source behaves exactly like a server source.
func FetchDirRecipe(dir string, entry Entry) (stack.Definition, error) {
	if err := entry.Validate(); err != nil {
		return stack.Definition{}, err
	}
	body, err := os.ReadFile(filepath.Join(dir, entry.File))
	if err != nil {
		return stack.Definition{}, fmt.Errorf("recipe %q: %w", entry.Name, err)
	}
	if int64(len(body)) > MaxRecipeBytes {
		return stack.Definition{}, fmt.Errorf("recipe %q: file exceeds %d bytes", entry.Name, MaxRecipeBytes)
	}
	return decodeRecipe(body, entry)
}

// decodeRecipe verifies a recipe body against its index entry and decodes it.
func decodeRecipe(body []byte, entry Entry) (stack.Definition, error) {
	if entry.SHA256 != "" {
		sum := sha256.Sum256(body)
		if hex.EncodeToString(sum[:]) != strings.ToLower(entry.SHA256) {
			return stack.Definition{}, fmt.Errorf("recipe %q: sha256 mismatch (index says %s, file hashes to %s) — refusing to install", entry.Name, entry.SHA256, hex.EncodeToString(sum[:]))
		}
	}
	def, err := stack.Decode(string(body))
	if err != nil {
		return stack.Definition{}, fmt.Errorf("recipe %q: invalid stack definition: %w", entry.Name, err)
	}
	if def.Name != entry.Name {
		return stack.Definition{}, fmt.Errorf("recipe %q: file declares stack name %q — name mismatch, refusing to install", entry.Name, def.Name)
	}
	return def, nil
}

// FindEntry locates a recipe by name in an index.
func (idx *Index) FindEntry(name string) (Entry, bool) {
	for _, e := range idx.Recipes {
		if e.Name == name {
			return e, true
		}
	}
	return Entry{}, false
}

// Install writes a fetched recipe into the local stacks directory. It
// refuses to overwrite an existing file unless force is set.
func Install(def stack.Definition, dir string, force bool) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, def.Name+".toml")
	if !force {
		if _, err := os.Stat(path); err == nil {
			return "", fmt.Errorf("%s already exists (use --force to overwrite)", path)
		}
	}
	data, err := stack.Encode(def)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// Publish writes a stack definition into dir as a recipe file and rebuilds
// dir/index.json from every recipe file in the directory. The directory is
// then ready to be served by any static file server or synced to one.
func Publish(dir string, def stack.Definition) error {
	if def.Name == "" {
		return fmt.Errorf("stack name is required")
	}
	if def.Recipe == nil {
		def.Recipe = &stack.RecipeMeta{}
	}
	if err := def.Recipe.Validate(); err != nil {
		return fmt.Errorf("recipe metadata: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := stack.Encode(def)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, def.Name+".toml"), []byte(data), 0o644); err != nil {
		return err
	}
	_, err = BuildIndex(dir)
	return err
}

// BuildIndex scans dir for *.toml recipe files and (re)writes dir/index.json
// with an entry per file, including sha256 digests. Existing index fields
// that cannot be derived from the files (the server "name") are preserved.
func BuildIndex(dir string) (*Index, error) {
	index, err := ScanDir(dir)
	if err != nil {
		return nil, err
	}
	out, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, IndexFile), append(out, '\n'), 0o644); err != nil {
		return nil, err
	}
	return index, nil
}

// ScanDir reads every *.toml recipe file in dir and builds an in-memory index
// with fresh sha256 digests. Unlike BuildIndex it writes nothing, so callers
// (the TUI wizard) always see the directory's current contents even when
// index.json is stale or absent. The server "name" is preserved from an
// existing index.json when present.
func ScanDir(dir string) (*Index, error) {
	index := &Index{Version: 1}
	if data, err := os.ReadFile(filepath.Join(dir, IndexFile)); err == nil {
		var old Index
		if json.Unmarshal(data, &old) == nil {
			index.Name = old.Name
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".toml") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		def, err := stack.Decode(string(data))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", entry.Name(), err)
		}
		sum := sha256.Sum256(data)
		e := Entry{
			Name:        def.Name,
			Description: def.Description,
			File:        entry.Name(),
			SHA256:      hex.EncodeToString(sum[:]),
		}
		if def.Recipe != nil {
			e.Author = def.Recipe.Author
			e.Version = def.Recipe.Version
			e.App = def.Recipe.App
			e.Tags = def.Recipe.Tags
			e.Notes = def.Recipe.Notes
		}
		index.Recipes = append(index.Recipes, e)
	}
	sort.Slice(index.Recipes, func(i, j int) bool { return index.Recipes[i].Name < index.Recipes[j].Name })
	return index, nil
}

// ExpandHome expands a leading "~" or "~/" in a configured directory path.
// Other values are returned unchanged.
func ExpandHome(path string) string {
	path = strings.TrimSpace(path)
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			if path == "~" {
				return home
			}
			return filepath.Join(home, path[2:])
		}
	}
	return path
}
