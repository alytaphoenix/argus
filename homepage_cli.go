package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
	"github.com/alytaphoenix/argus/homepage"
)

const homepageUsage = `Usage:
  argus homepage [--listen ADDR]     Serve the live index page (blocks)
  argus homepage --once              Print the static HTML to stdout

Builds a dynamic homelab index page from the service inventory: every
enabled service gets a card linking to the right address (Traefik FQDN when
a domain is configured, direct host:port otherwise) with a live status probe.
The served page re-probes services every 30 seconds.

  --listen ADDR   bind address (default: [homepage] listen, then 127.0.0.1:8080)
  --once          render once to stdout instead of serving (static build)

The page lists every service — keep it on loopback or behind an
authenticated reverse proxy (e.g. flag it for SSO with ` + "`s`" + `).
`

func runHomepage(args []string) {
	if printSubHelp(homepageUsage, args) {
		return
	}
	fs := flag.NewFlagSet("argus homepage", flag.ExitOnError)
	listen := fs.String("listen", "", "bind address")
	once := fs.Bool("once", false, "render static HTML to stdout")
	_ = fs.Parse(args)

	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus homepage: %v\n", configErrorHint(fmt.Errorf("config error: %w", err)))
		os.Exit(1)
	}

	database, err := db.Open()
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus homepage: db warning: %v (continuing without local inventory)\n", err)
		database = nil
	}
	if database != nil {
		defer database.Close()
	}

	srv := homepage.NewServer(database, cfg)

	if *once {
		html, err := srv.RenderOnce()
		if err != nil {
			fmt.Fprintf(os.Stderr, "argus homepage: %v\n", err)
			os.Exit(1)
		}
		fmt.Print(html)
		return
	}

	addr := *listen
	if addr == "" {
		addr = cfg.Homepage.Listen
	}
	if addr == "" {
		addr = "127.0.0.1:8080"
	}

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	fmt.Fprintf(os.Stderr, "argus homepage: serving index on http://%s/ (ctrl+c to stop)\n", addr)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "argus homepage: %v\n", err)
		os.Exit(1)
	}
}

// startHomepageServer runs the embedded index server in the background when
// [homepage] listen is configured. Mirrors the metrics server pattern: logs
// to a file, never stderr (the TUI owns the terminal).
func startHomepageServer(listen string, database *db.DB, cfg *config.Config, logger *log.Logger) error {
	srv := homepage.NewServer(database, cfg)
	httpSrv := &http.Server{
		Addr:              listen,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	logger.Printf("argus homepage listening on http://%s/", listen)
	return httpSrv.ListenAndServe()
}
