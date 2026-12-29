package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/recipe"
	"github.com/alytaphoenix/argus/stack"
)

const recipeUsage = `Usage:
  argus recipe servers                      # list configured recipe servers
  argus recipe list [TERM] [--server NAME]  # browse recipes on the servers
  argus recipe show NAME [--server NAME]    # show a recipe's metadata + TOML
  argus recipe install NAME [--server NAME] [--force] [--target MINION]
  argus recipe publish NAME --dir DIR [--author A] [--version V] [--tags a,b]

Recipes are full stack definitions with a [recipe] metadata block, served by
any static HTTP(S) server as index.json + one .toml file per recipe. Servers
are configured in config.toml:

  [[recipes.servers]]
  name  = "local"
  url   = "http://192.168.0.10:8080"
  token = ""        # optional bearer token

install writes the recipe into ~/.config/argus/stacks/ like any other stack;
review it with "argus stack show NAME" and apply it with
"argus stack apply NAME --yes". publish writes the recipe file and rebuilds
index.json in --dir, ready to serve or sync to a server.
`

const recipeListUsage = `Usage: argus recipe list [TERM] [--server NAME]

Fetch the index from every configured recipe server (or just --server NAME)
and print the recipes. TERM filters by name, description, or tag.
`

const recipeShowUsage = `Usage: argus recipe show NAME [--server NAME]

Fetch a recipe from the configured servers and print its metadata and full
stack definition.
`

const recipeInstallUsage = `Usage: argus recipe install NAME [--server NAME] [--force] [--target MINION]

Fetch a recipe, verify its sha256 against the server index, and write it to
~/.config/argus/stacks/NAME.toml. --force overwrites an existing file;
--target overrides the Salt minion the stack targets. Nothing is applied:
review with "argus stack show NAME" and apply with
"argus stack apply NAME --yes".
`

const recipePublishUsage = `Usage: argus recipe publish NAME --dir DIR [--author A] [--version V] [--tags a,b] [--app ID]

Write the stack NAME from ~/.config/argus/stacks/ into DIR as a recipe file
and rebuild DIR/index.json from every recipe file in DIR. Serve DIR with any
static file server (or sync it to one) to share the recipes.
`

func runRecipe(args []string) {
	if len(args) > 0 && isHelpArg(args[0]) {
		fmt.Print(recipeUsage)
		return
	}
	rejectLeadingFlags("argus recipe", recipeUsage, args)
	cmd := "list"
	if len(args) > 0 {
		cmd = args[0]
		args = args[1:]
	}
	switch cmd {
	case "servers":
		runRecipeServers(args)
	case "list", "ls":
		runRecipeList(args)
	case "show", "cat":
		runRecipeShow(args)
	case "install", "get":
		runRecipeInstall(args)
	case "publish", "pub":
		runRecipePublish(args)
	default:
		fmt.Fprintf(os.Stderr, "argus recipe: unknown command %q\n\n%s", cmd, recipeUsage)
		os.Exit(2)
	}
}

// recipeServers loads the config and returns the configured servers as
// recipe.Server values, validated. The local [recipes] dir, when set, is
// appended as a file:// pseudo-server so it works everywhere a server does.
func recipeServers(cfg *config.Config) ([]recipe.Server, error) {
	servers, err := recipe.ServersFromConfig(cfg.Recipes.Servers)
	if err != nil {
		return nil, err
	}
	if dir := recipe.ExpandHome(cfg.Recipes.Dir); dir != "" {
		for _, s := range servers {
			if s.Name == "local repo" {
				return nil, fmt.Errorf("a configured server is already named %q; rename it or the [recipes] dir source", "local repo")
			}
		}
		servers = append(servers, recipe.Server{Name: "local repo", URL: "file://" + dir})
	}
	return servers, nil
}

// fetchOneRecipe reads a recipe from an HTTP(S) server or, for file://
// pseudo-servers, from the local recipe repo dir.
func fetchOneRecipe(ctx context.Context, client *recipe.Client, server recipe.Server, entry recipe.Entry) (stack.Definition, error) {
	if dir, ok := strings.CutPrefix(server.URL, "file://"); ok {
		return recipe.FetchDirRecipe(dir, entry)
	}
	return client.FetchRecipe(ctx, server, entry)
}

func pickRecipeServer(servers []recipe.Server, name string) ([]recipe.Server, error) {
	if name == "" {
		return servers, nil
	}
	for _, s := range servers {
		if s.Name == name {
			return []recipe.Server{s}, nil
		}
	}
	return nil, fmt.Errorf("unknown recipe server %q (configure [[recipes.servers]] in config.toml)", name)
}

func runRecipeServers(args []string) {
	if printSubHelp("Usage: argus recipe servers", args) {
		return
	}
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", configErrorHint(err))
		os.Exit(1)
	}
	servers, err := recipeServers(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe: %v\n", err)
		os.Exit(1)
	}
	if len(servers) == 0 {
		fmt.Println("No recipe servers configured. Add [[recipes.servers]] to config.toml.")
		return
	}
	for _, s := range servers {
		token := ""
		if s.Token != "" {
			token = " (token configured)"
		}
		fmt.Printf("%-16s %s%s\n", s.Name, s.URL, token)
	}
}

// fetchIndexes retrieves the index from each server, collecting per-server
// errors instead of failing the whole listing.
func fetchIndexes(ctx context.Context, client *recipe.Client, servers []recipe.Server) ([]recipe.Server, []*recipe.Index, []error) {
	var okServers []recipe.Server
	var indexes []*recipe.Index
	var errs []error
	for _, s := range servers {
		var idx *recipe.Index
		var err error
		if dir, ok := strings.CutPrefix(s.URL, "file://"); ok {
			// Local recipe repo dir: scan fresh from disk.
			idx, err = recipe.ScanDir(dir)
		} else {
			idx, err = client.FetchIndex(ctx, s)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		okServers = append(okServers, s)
		indexes = append(indexes, idx)
	}
	return okServers, indexes, errs
}

func runRecipeList(args []string) {
	if printSubHelp(recipeListUsage, args) {
		return
	}
	fs := flag.NewFlagSet("argus recipe list", flag.ExitOnError)
	serverFlag := fs.String("server", "", "only query this server")
	_ = fs.Parse(reorderStackArgs(args, "server"))
	term := strings.ToLower(strings.TrimSpace(fs.Arg(0)))

	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", configErrorHint(err))
		os.Exit(1)
	}
	servers, err := recipeServers(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe: %v\n", err)
		os.Exit(1)
	}
	servers, err = pickRecipeServer(servers, *serverFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe: %v\n", err)
		os.Exit(1)
	}
	if len(servers) == 0 {
		fmt.Fprintln(os.Stderr, "argus recipe: no recipe servers configured (see argus recipe --help)")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	okServers, indexes, errs := fetchIndexes(ctx, recipe.NewClient(), servers)
	for _, err := range errs {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}

	type row struct {
		server string
		entry  recipe.Entry
	}
	var rows []row
	for i, idx := range indexes {
		for _, e := range idx.Recipes {
			if term != "" && !strings.Contains(strings.ToLower(e.Name), term) &&
				!strings.Contains(strings.ToLower(e.Description), term) &&
				!strings.Contains(strings.ToLower(strings.Join(e.Tags, " ")), term) {
				continue
			}
			rows = append(rows, row{server: okServers[i].Name, entry: e})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].server != rows[j].server {
			return rows[i].server < rows[j].server
		}
		return rows[i].entry.Name < rows[j].entry.Name
	})
	if len(rows) == 0 {
		fmt.Println("No recipes found.")
		return
	}
	fmt.Printf("%-12s %-24s %-10s %-20s %s\n", "SERVER", "RECIPE", "VERSION", "AUTHOR", "DESCRIPTION")
	for _, r := range rows {
		fmt.Printf("%-12s %-24s %-10s %-20s %s\n",
			r.server, r.entry.Name, r.entry.Version, r.entry.Author, r.entry.Description)
	}
}

// findRecipe locates a recipe entry across the selected servers.
func findRecipe(ctx context.Context, client *recipe.Client, servers []recipe.Server, name string) (recipe.Server, recipe.Entry, *recipe.Index, error) {
	okServers, indexes, errs := fetchIndexes(ctx, client, servers)
	for i, idx := range indexes {
		if entry, ok := idx.FindEntry(name); ok {
			return okServers[i], entry, idx, nil
		}
	}
	if len(errs) > 0 && len(indexes) == 0 {
		return recipe.Server{}, recipe.Entry{}, nil, errs[0]
	}
	return recipe.Server{}, recipe.Entry{}, nil, fmt.Errorf("recipe %q not found on any configured server", name)
}

func runRecipeShow(args []string) {
	if printSubHelp(recipeShowUsage, args) {
		return
	}
	fs := flag.NewFlagSet("argus recipe show", flag.ExitOnError)
	serverFlag := fs.String("server", "", "only query this server")
	_ = fs.Parse(reorderStackArgs(args, "server"))
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "argus recipe show: NAME is required")
		os.Exit(2)
	}
	name := fs.Arg(0)

	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", configErrorHint(err))
		os.Exit(1)
	}
	servers, err := recipeServers(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe: %v\n", err)
		os.Exit(1)
	}
	servers, err = pickRecipeServer(servers, *serverFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	client := recipe.NewClient()
	server, entry, _, err := findRecipe(ctx, client, servers, name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe: %v\n", err)
		os.Exit(1)
	}
	def, err := fetchOneRecipe(ctx, client, server, entry)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("recipe:     %s\nserver:     %s\nversion:    %s\nauthor:     %s\n",
		entry.Name, server.Name, entry.Version, entry.Author)
	if len(entry.Tags) > 0 {
		fmt.Printf("tags:       %s\n", strings.Join(entry.Tags, ", "))
	}
	if entry.Notes != "" {
		fmt.Printf("notes:      %s\n", entry.Notes)
	}
	fmt.Printf("target:     %s\nservices:   %d\n\n", def.Target, len(def.Services))
	encoded, err := stack.Encode(def)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe: %v\n", err)
		os.Exit(1)
	}
	fmt.Print(encoded)
}

func runRecipeInstall(args []string) {
	if printSubHelp(recipeInstallUsage, args) {
		return
	}
	fs := flag.NewFlagSet("argus recipe install", flag.ExitOnError)
	serverFlag := fs.String("server", "", "only query this server")
	force := fs.Bool("force", false, "overwrite an existing stack file")
	target := fs.String("target", "", "override the Salt minion in the recipe")
	_ = fs.Parse(reorderStackArgs(args, "server", "target"))
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "argus recipe install: NAME is required")
		os.Exit(2)
	}
	name := fs.Arg(0)

	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", configErrorHint(err))
		os.Exit(1)
	}
	servers, err := recipeServers(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe: %v\n", err)
		os.Exit(1)
	}
	servers, err = pickRecipeServer(servers, *serverFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	client := recipe.NewClient()
	server, entry, _, err := findRecipe(ctx, client, servers, name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe: %v\n", err)
		os.Exit(1)
	}
	def, err := fetchOneRecipe(ctx, client, server, entry)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe: %v\n", err)
		os.Exit(1)
	}
	if *target != "" {
		// A defaulted minion_id follows --target; an explicit one wins.
		if p := def.Provision; p != nil && (p.MinionID == "" || p.MinionID == def.Target) {
			p.MinionID = *target
		}
		def.Target = *target
	}
	path, err := recipe.Install(def, stack.DefaultDir(), *force)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe install: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Installed recipe %s from server %q → %s\n", name, server.Name, path)
	fmt.Printf("Review it with: argus stack show %s\n", name)
	fmt.Printf("Apply it with:  argus stack apply %s --yes\n", name)
}

func runRecipePublish(args []string) {
	if printSubHelp(recipePublishUsage, args) {
		return
	}
	fs := flag.NewFlagSet("argus recipe publish", flag.ExitOnError)
	dir := fs.String("dir", "", "directory to write the recipe + index.json into")
	author := fs.String("author", "", "recipe author")
	version := fs.String("version", "", "recipe version, e.g. 1.0.0")
	tags := fs.String("tags", "", "comma-separated tags")
	app := fs.String("app", "", "catalog app id this recipe implements")
	_ = fs.Parse(reorderStackArgs(args, "dir", "author", "version", "tags", "app"))
	if fs.NArg() != 1 || *dir == "" {
		fmt.Fprintln(os.Stderr, "argus recipe publish: NAME and --dir are required")
		os.Exit(2)
	}
	name := fs.Arg(0)

	def, err := stack.LoadFile(stack.DefaultDir() + "/" + name + ".toml")
	if err != nil {
		// Fall back to built-ins so `argus recipe publish servarr` works too.
		builtins, bErr := stack.Builtins()
		if bErr != nil {
			fmt.Fprintf(os.Stderr, "argus recipe publish: %v\n", err)
			os.Exit(1)
		}
		found := false
		for _, b := range builtins {
			if b.Name == name {
				def, found = b, true
				break
			}
		}
		if !found {
			fmt.Fprintf(os.Stderr, "argus recipe publish: no stack %q in %s or the built-ins\n", name, stack.DefaultDir())
			os.Exit(1)
		}
	}

	meta := &stack.RecipeMeta{}
	if def.Recipe != nil {
		*meta = *def.Recipe
	}
	if *author != "" {
		meta.Author = *author
	}
	if *version != "" {
		meta.Version = *version
	}
	if *app != "" {
		meta.App = *app
	}
	if *tags != "" {
		meta.Tags = nil
		for _, tag := range strings.Split(*tags, ",") {
			if tag = strings.TrimSpace(tag); tag != "" {
				meta.Tags = append(meta.Tags, tag)
			}
		}
	}
	def.Recipe = meta

	if err := recipe.Publish(*dir, def); err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe publish: %v\n", err)
		os.Exit(1)
	}
	idx, err := recipe.BuildIndex(*dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus recipe publish: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Published %s to %s (%d recipe(s) in index)\n", name, *dir, len(idx.Recipes))
	fmt.Println("Serve the directory with any static file server, or sync it to one,")
	fmt.Println("then add it to config.toml as a [[recipes.servers]] entry.")
}
