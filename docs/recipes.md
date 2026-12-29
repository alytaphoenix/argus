# Shareable recipes

A recipe is a complete [stack](service-stacks.md) definition plus a `[recipe]`
metadata block, published on a plain static HTTP(S) server. Recipes let you
share working service setups — to yourself across machines, to your LAN, or to
others — and install them with one command or straight from the TUI wizard.

## Recipe format

A recipe is a single `.toml` file: an ordinary stack definition with an
optional `[recipe]` table carrying the sharing metadata.

```toml
name        = "sonarr"
description = "Sonarr with standard LinuxServer defaults"
target      = "media01"           # replaced at install time if you pass --target
install_root = "/opt/argus/sonarr"

[recipe]
author  = "you"
version = "1.2.0"
app     = "sonarr"                  # optional catalog app id
tags    = ["media", "arr"]
notes   = "Mount /mnt/media at media_root before applying."

[[service]]
id    = "sonarr"
image = "lscr.io/linuxserver/sonarr:latest"
port  = 8989
health_path = "/ping"
```

The stack name and description live at the top level as usual; `[recipe]` only
adds author, version, app, tags, and notes. Renderers ignore the table, so a
recipe file works everywhere a stack file does — `argus stack show/apply`, the
TUI, the formula registry. Metadata is validated on decode: whitespace in
author/version/app, invalid tags, or control characters in notes fail the
whole file, so a typo never silently changes behavior.

## Server layout

A recipe server is any static file server hosting two kinds of files at its
base URL:

```text
<base>/
  index.json        # the catalog
  sonarr.toml       # one file per recipe
  servarr.toml
```

`index.json` lists every recipe with its metadata and a sha256 of its file:

```json
{
  "version": 1,
  "name": "My recipes",
  "recipes": [
    {
      "name": "sonarr",
      "description": "Sonarr with standard LinuxServer defaults",
      "author": "you",
      "version": "1.2.0",
      "app": "sonarr",
      "tags": ["media", "arr"],
      "notes": "Mount /mnt/media at media_root before applying.",
      "file": "sonarr.toml",
      "sha256": "…"
    }
  ]
}
```

Any web server works — nginx or Caddy on a LAN box, a VPS, GitHub Pages, even
`python3 -m http.server` for a quick local share. Private servers can require
a bearer token, configured per server.

## Configuring servers

```toml
# Optional: a local recipe repository directory. The TUI wizard scans it like
# a server (fresh from disk, so stale index.json never hides recipes), shows
# its recipes in the picker, and publishes every service you create in the
# wizard into it automatically (with overwrite confirmation). The directory
# may be a git checkout — argus only reads/writes files; git pull/push stays
# manual or via your own tooling. ~ is expanded.
[recipes]
dir = "~/argus-recipes"

[[recipes.servers]]
name  = "local"
url   = "http://192.168.0.10:8080"
token = ""        # optional bearer token for private servers

[[recipes.servers]]
name = "community"
url  = "https://recipes.example.com"
```

Server names must be unique; URLs must be `http://` or `https://`. The `[recipes]`
dir appears everywhere a server does — `argus recipe list/show/install` treat it
as a `local repo` source, and the wizard picker shows it under
`── recipes: local repo ──`.

## CLI

```bash
argus recipe servers                     # list configured servers
argus recipe list [TERM] [--server NAME] # browse; TERM filters name/description/tags
argus recipe show NAME [--server NAME]   # metadata + full TOML
argus recipe install NAME [--server NAME] [--force] [--target MINION]
argus recipe publish NAME --dir DIR [--author A] [--version V] [--tags a,b] [--app ID]
```

`install` fetches the recipe, **verifies its sha256 against the index entry**,
checks the file's stack name matches the index name, and writes it to
`~/.config/argus/stacks/NAME.toml`. It refuses to overwrite without `--force`.
Nothing is applied — review with `argus stack show NAME`, adjust the target (or
pass `--target` at install), then `argus stack apply NAME --yes`.

`publish` takes a stack from your stacks directory (or a built-in), stamps the
`[recipe]` metadata from the flags, writes the file into `--dir`, and rebuilds
`DIR/index.json` from every recipe file in the directory (preserving the
server "name" field). Serve or sync that directory to share:

```bash
argus recipe publish servarr --dir ~/public/recipes --author me --version 1.0.0 --tags media
cd ~/public/recipes && python3 -m http.server 8080     # quick LAN share
# or: rsync -av ~/public/recipes/ user@vps:/var/www/recipes/
```

## TUI wizard

The new-service wizard (`n` on the Services tab) fetches the indexes of all
configured servers when it opens. The app picker lists built-in catalog apps
first, then each server's recipes under a `── recipes: <server> ──` heading
(with version), then the generic entry. Filtering searches recipe names,
descriptions, and tags too.

Selecting a recipe downloads it (sha256-verified) and switches the wizard to
recipe mode: you pick a target — an existing minion (any `[provision]` block
the recipe shipped with is dropped) or a new VM (a fresh provision block is
attached) — then review the full multi-service TOML, edit it in `$EDITOR` if you
like, and save/apply exactly like a generated stack.

## The local recipe repo dir

With `[recipes] dir` set, the wizard manages the directory as the server side
of your recipe workflow:

- **Auto-read**: on open, the wizard scans the dir fresh from disk (not the
  possibly-stale `index.json`) and lists its recipes in the picker under
  `── recipes: local repo ──`. Selecting one reads it from disk with the same
  sha256/name verification as a server fetch, then continues in recipe mode.
  Importing into your stacks dir happens when you save — with the usual
  overwrite confirmation.
- **Auto-publish**: saving or applying a service you created writes it into
  the dir as `<name>.toml` and rebuilds `index.json`, so it is shared
  immediately (serve the dir, or `git commit && git push` if it is a checkout).
  Existing files trigger the overwrite confirmation first. A recipe that came
  from the repo dir itself is not re-published. A publish failure (unwritable
  dir) is shown as a warning and never blocks the local save.

The CLI honors the dir too: `argus recipe list` scans it alongside HTTP
servers, and `argus recipe install NAME` can install straight from it.

## Trust model

Installing a recipe means running its container images on your infrastructure,
so treat recipe servers like you treat package repositories:

- **sha256 verification** catches tampering and corrupted downloads — the
  digest comes from the same server as the file, so it proves integrity, not
  authenticity. A compromised server can update both.
- **Use HTTPS and tokens** for anything beyond a trusted LAN; a bearer token
  keeps a private server private but does not verify content.
- **Review before applying**: `install` never applies. Read the TOML
  (`argus recipe show`, or the wizard's review step) — check images, ports,
  `cap_add`, `devices`, and volume mounts — then apply deliberately.
- Recipe files are validated with the same strict schema as local stacks:
  unknown keys, path traversal in file names, and name mismatches between
  index and file are all refused.
