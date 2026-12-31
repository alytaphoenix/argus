package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/db"
	"github.com/alytaphoenix/argus/inventory"
	"github.com/alytaphoenix/argus/ipam"
	"github.com/alytaphoenix/argus/wiring"
)

const inventoryUsage = `Usage: argus inventory [--out FILE] [--json] [--offline]

Generate a markdown inventory document of the homelab: live Proxmox nodes
and guests (with primary IPs), plus argus's local inventory — service
registry, IPAM subnets and assignments, provisioned VMs, and any IPAM
conflicts.

  --out FILE   write the markdown to FILE instead of stdout
  --json       emit the inventory data as JSON instead of markdown
  --offline    skip live Proxmox queries (local database only)
`

func runInventory(args []string) {
	if printSubHelp(inventoryUsage, args) {
		return
	}
	// No subcommands here — flags are the arguments, so unlike the
	// subcommand-dispatched CLIs there is no rejectLeadingFlags guard.
	fs := flag.NewFlagSet("argus inventory", flag.ExitOnError)
	out := fs.String("out", "", "write markdown to FILE instead of stdout")
	jsonOut := fs.Bool("json", false, "emit JSON instead of markdown")
	offline := fs.Bool("offline", false, "skip live Proxmox queries")
	_ = fs.Parse(args)

	input, err := buildInventoryInput(*offline)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus inventory: %v\n", err)
		os.Exit(1)
	}

	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(input); err != nil {
			fmt.Fprintf(os.Stderr, "argus inventory: %v\n", err)
			os.Exit(1)
		}
		return
	}

	doc := inventory.Render(input)
	if *out == "" {
		fmt.Print(doc)
		return
	}
	if err := os.WriteFile(*out, []byte(doc), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "argus inventory: write %s: %v\n", *out, err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "wrote %s\n", *out)
}

// buildInventoryInput assembles the inventory document input from the local
// database and, unless offline, live Proxmox queries.
func buildInventoryInput(offline bool) (inventory.Input, error) {
	input := inventory.Input{GeneratedAt: time.Now()}

	cfg, err := loadConfig()
	if err != nil {
		return input, configErrorHint(fmt.Errorf("config error: %w", err))
	}
	input.Domain = cfg.Globals.Domain
	input.ProxmoxHost = cfg.Host

	// Local database inventory (optional — a missing db must not block doc
	// generation from live data alone).
	database, err := db.Open()
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus inventory: db warning: %v (continuing without local inventory)\n", err)
	} else {
		defer database.Close()
		if services, err := database.Services(); err == nil {
			input.Services = services
		}
		if subnets, err := database.Subnets(); err == nil {
			input.Subnets = subnets
		}
		if assignments, err := database.IPAssignments(); err == nil {
			input.Assignments = assignments
		}
		if vms, err := database.ProvisionedVMs(); err == nil {
			input.Provisioned = vms
		}
		if certs, err := database.Certificates(); err == nil {
			input.Certificates = certs
		}
		if recs, err := database.DNSRecordsAll(); err == nil {
			input.DNSRecords = recs
		}
		input.Conflicts = ipam.Detect(input.Subnets, input.Assignments, ipam.ObservedFromDB(database))
	}

	if offline {
		return input, nil
	}

	// Live Proxmox inventory.
	if err := cfg.Validate(); err != nil {
		return input, configErrorHint(err)
	}
	client := api.NewClient(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	nodes, err := client.Nodes(ctx)
	if err != nil {
		return input, fmt.Errorf("proxmox: %w", err)
	}
	for _, n := range nodes {
		ni := inventory.NodeInfo{Node: n}
		guests, err := client.Guests(ctx, n.Name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "argus inventory: %s: %v\n", n.Name, err)
			input.Nodes = append(input.Nodes, ni)
			continue
		}
		for _, g := range guests {
			gi := inventory.GuestInfo{Guest: g}
			if g.Status == "running" {
				gi.IP = client.GuestPrimaryIP(ctx, g.Node, g.Type, g.VMID)
				if gi.IP == "" {
					// No qemu-agent answer: fall back to the static
					// cloud-init/network config so the doc still shows
					// an address for agent-less guests.
					gi.IP = client.GuestConfigIP(ctx, g.Node, g.Type, g.VMID)
				}
			}
			ni.Guests = append(ni.Guests, gi)
		}
		input.Nodes = append(input.Nodes, ni)
	}

	// Best-effort: refresh the tracked certificate + DNS state from live
	// sources so the document reflects reality, not just the last wiring
	// apply. Failures are non-fatal — the cached rows still render.
	if database != nil && cfg.Salt.URL != "" {
		if saltClient, sErr := api.NewSaltClient(cfg.Salt); sErr == nil {
			syncCtx, syncCancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer syncCancel()
			dnsClient := api.NewTechnitiumClient(cfg.Technitium)
			if sErr := wiring.SyncStatus(syncCtx, saltClient, dnsClient, database, input.Services, wiring.FromConfig(cfg)); sErr != nil {
				fmt.Fprintf(os.Stderr, "argus inventory: status sync warning: %v\n", sErr)
			}
			if certs, cErr := database.Certificates(); cErr == nil {
				input.Certificates = certs
			}
			if recs, rErr := database.DNSRecordsAll(); rErr == nil {
				input.DNSRecords = recs
			}
		}
	}
	return input, nil
}
