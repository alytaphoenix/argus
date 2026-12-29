package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	gkr "github.com/alytaphoenix/argus/keyring"
	"github.com/alytaphoenix/argus/sso"
)

const ssoUsage = `Usage:
  argus sso ui                        Interactive TUI for user management
  argus sso users                      List Authelia users
  argus sso passwd <user>              Reset a user's password (generates secure random,
                                       saves to keychain, prints once)
  argus sso passwd <user> --password X Reset to a specific password
  argus sso add-user [flags] <user>   Add a new user (generates password)
    --name "Display Name" --email x@y --groups admins,dev
    (flags must come BEFORE the username)
  argus sso remove-user <user>         Remove a user (confirms)

User management for the Authelia SSO provider. Operations run on the node
configured by [sso] node (defaults to the salt master minion) via salt-api.

Passwords are generated from an unambiguous charset (no 0/O, 1/l/I) and
stored in the macOS Keychain under "sso_user_<username>" so they are never
lost. Retrieve with:
  security find-generic-password -s argus -a sso_user_<username> -w
`

// ssoNode resolves which minion runs Authelia.
func ssoNode(cfg *config.Config) string {
	if n := strings.TrimSpace(cfg.SSO.Node); n != "" {
		return n
	}
	if n := strings.TrimSpace(cfg.Salt.MasterMinion); n != "" {
		return n
	}
	return "proxmox"
}

// ssoSaltClient builds an authenticated salt client from the loaded config.
func ssoSaltClient(cfg *config.Config) (*api.SaltClient, error) {
	gkr.Overlay(&cfg.Salt.Password, gkr.KeySaltPassword)
	return api.NewSaltClient(cfg.Salt)
}

func runSSO(args []string) {
	if printSubHelp(ssoUsage, args) {
		return
	}
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, ssoUsage)
		os.Exit(2)
	}

	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus sso: %v\n", configErrorHint(fmt.Errorf("config error: %w", err)))
		os.Exit(1)
	}
	if strings.TrimSpace(cfg.SSO.URL) == "" {
		fmt.Fprintln(os.Stderr, "argus sso: [sso] url is not configured — set up Authelia first")
		os.Exit(1)
	}

	salt, err := ssoSaltClient(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus sso: salt client: %v\n", err)
		os.Exit(1)
	}
	ctx := context.Background()
	node := ssoNode(cfg)
	usersPath := strings.TrimSpace(cfg.SSO.UsersPath)

	switch args[0] {
	case "ui":
		runSSOUI(cfg, salt, node, usersPath)
	case "users":
		runSSOUsers(ctx, salt, node, usersPath)
	case "passwd":
		runSSOPasswd(ctx, salt, node, usersPath, cfg, args[1:])
	case "add-user":
		runSSOAddUser(ctx, salt, node, usersPath, cfg, args[1:])
	case "remove-user":
		runSSORemoveUser(ctx, salt, node, usersPath, args[1:])
	default:
		fmt.Fprintf(os.Stderr, "argus sso: unknown subcommand %q\n\n%s\n", args[0], ssoUsage)
		os.Exit(2)
	}
}

func runSSOUsers(ctx context.Context, salt *api.SaltClient, node, usersPath string) {
	users, err := sso.ListUsers(ctx, salt, node, usersPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus sso users: %v\n", err)
		os.Exit(1)
	}
	if len(users) == 0 {
		fmt.Println("No users found.")
		return
	}
	fmt.Printf("%-16s %-24s %-30s %s\n", "USERNAME", "DISPLAY NAME", "EMAIL", "GROUPS")
	for _, u := range users {
		disabled := ""
		if u.Disabled {
			disabled = " (disabled)"
		}
		fmt.Printf("%-16s %-24s %-30s %s%s\n",
			u.Username, u.DisplayName, u.Email, strings.Join(u.Groups, ","), disabled)
	}
	fmt.Printf("\n%d user(s) on node %q\n", len(users), node)
}

func runSSOPasswd(ctx context.Context, salt *api.SaltClient, node, usersPath string, cfg *config.Config, args []string) {
	fs := flag.NewFlagSet("argus sso passwd", flag.ExitOnError)
	password := fs.String("password", "", "specific password (default: generate secure random)")
	noKeychain := fs.Bool("no-keychain", false, "don't save to keychain")
	_ = fs.Parse(args)
	rest := fs.Args()
	if len(rest) == 0 {
		fmt.Fprintln(os.Stderr, "argus sso passwd: username required")
		os.Exit(2)
	}
	username := rest[0]

	// Verify user exists first
	users, err := sso.ListUsers(ctx, salt, node, usersPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus sso passwd: %v\n", err)
		os.Exit(1)
	}
	found := false
	for _, u := range users {
		if u.Username == username {
			found = true
			break
		}
	}
	if !found {
		fmt.Fprintf(os.Stderr, "argus sso passwd: user %q not found\n", username)
		os.Exit(1)
	}

	pw := *password
	if pw == "" {
		pw = sso.GeneratePassword(20)
	}

	if err := sso.SetPassword(ctx, salt, node, usersPath, username, pw); err != nil {
		fmt.Fprintf(os.Stderr, "argus sso passwd: %v\n", err)
		os.Exit(1)
	}

	// Save to keychain
	key := gkr.SSOUserKey(username)
	if !*noKeychain {
		if err := gkr.Save(key, pw); err != nil {
			fmt.Fprintf(os.Stderr, "warning: keychain save failed: %v\n", err)
		}
	}

	fmt.Printf("Password updated for %q on node %q.\n", username, node)
	fmt.Printf("  Password: %s\n", pw)
	if !*noKeychain {
		fmt.Printf("  Saved to keychain: %s\n", key)
		fmt.Printf("  Retrieve: security find-generic-password -s argus -a %s -w\n", key)
	}
}

func runSSOAddUser(ctx context.Context, salt *api.SaltClient, node, usersPath string, cfg *config.Config, args []string) {
	fs := flag.NewFlagSet("argus sso add-user", flag.ExitOnError)
	name := fs.String("name", "", "display name")
	email := fs.String("email", "", "email address")
	groups := fs.String("groups", "dev", "comma-separated groups")
	password := fs.String("password", "", "specific password (default: generate)")
	_ = fs.Parse(args)
	rest := fs.Args()
	if len(rest) == 0 {
		fmt.Fprintln(os.Stderr, "argus sso add-user: username required")
		os.Exit(2)
	}
	username := rest[0]

	pw := *password
	if pw == "" {
		pw = sso.GeneratePassword(20)
	}

	user := sso.User{
		Username:    username,
		DisplayName: *name,
		Email:       *email,
		Groups:      strings.Split(*groups, ","),
	}
	if user.DisplayName == "" {
		user.DisplayName = username
	}

	if err := sso.AddUser(ctx, salt, node, usersPath, user, pw); err != nil {
		fmt.Fprintf(os.Stderr, "argus sso add-user: %v\n", err)
		os.Exit(1)
	}

	key := gkr.SSOUserKey(username)
	if err := gkr.Save(key, pw); err != nil {
		fmt.Fprintf(os.Stderr, "warning: keychain save failed: %v\n", err)
	}

	fmt.Printf("User %q added on node %q.\n", username, node)
	fmt.Printf("  Password: %s\n", pw)
	fmt.Printf("  Saved to keychain: %s\n", key)
}

func runSSORemoveUser(ctx context.Context, salt *api.SaltClient, node, usersPath string, args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "argus sso remove-user: username required")
		os.Exit(2)
	}
	username := args[0]

	// Confirm
	fmt.Printf("Remove user %q from Authelia on node %q? [y/N] ", username, node)
	var answer string
	fmt.Scanln(&answer)
	if strings.ToLower(strings.TrimSpace(answer)) != "y" {
		fmt.Println("Aborted.")
		return
	}

	if err := sso.RemoveUser(ctx, salt, node, usersPath, username); err != nil {
		fmt.Fprintf(os.Stderr, "argus sso remove-user: %v\n", err)
		os.Exit(1)
	}

	// Remove from keychain too
	key := gkr.SSOUserKey(username)
	if err := gkr.Delete(key); err != nil {
		// Non-fatal — key may not exist
		_ = err
	}

	fmt.Printf("User %q removed.\n", username)
}
