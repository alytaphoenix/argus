package main

import (
	"fmt"
	"os"
	"strings"
)

// isHelpArg reports whether s asks for help.
func isHelpArg(s string) bool {
	switch s {
	case "-h", "--help", "help":
		return true
	}
	return false
}

// hasHelpArg reports whether any argument asks for help. Help is honored
// anywhere in the argument list so `argus <cmd> <sub> --help` never gets
// misparsed as a positional argument or a flag value.
func hasHelpArg(args []string) bool {
	for _, a := range args {
		if isHelpArg(a) {
			return true
		}
	}
	return false
}

// rejectLeadingFlags exits with a usage error when the first argument is a
// flag. Subcommand dispatch looks at args[0], so a leading flag would
// otherwise be silently misparsed (e.g. `argus bootstrap --dry-run apply`
// used to run "plan" and swallow "apply").
func rejectLeadingFlags(prog, usage string, args []string) {
	if len(args) > 0 && strings.HasPrefix(args[0], "-") && args[0] != "-" {
		fmt.Fprintf(os.Stderr, "%s: flags must come after the subcommand, e.g. %s\n\n%s\n",
			prog, firstUsageLine(usage), usage)
		os.Exit(2)
	}
}

// firstUsageLine returns the first "argus ..." example line of a usage text,
// used to suggest the correct flag ordering in error messages.
func firstUsageLine(usage string) string {
	for _, line := range strings.Split(usage, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "argus ") {
			return strings.Join(strings.Fields(line), " ")
		}
	}
	return "argus " + usage
}

// printSubHelp prints per-subcommand help to stdout. Every subcommand
// function calls this before flag parsing so help always reaches the curated
// usage text instead of the flag package's stderr output.
func printSubHelp(usage string, args []string) bool {
	if hasHelpArg(args) {
		fmt.Print(usage)
		return true
	}
	return false
}

// configErrorHint wraps a config/validation error with an actionable next
// step for CLI users. Validate itself stays terse because the TUI setup
// screen also displays its text.
func configErrorHint(err error) error {
	return fmt.Errorf("%w\nhint: run 'argus config' to edit the config file, or set PROXMOX_HOST and PROXMOX_TOKEN_ID/PROXMOX_SECRET (or PROXMOX_USERNAME/PROXMOX_PASSWORD) env vars", err)
}

// extractJSONFlag pulls a --json flag out of an argument list. Subcommands
// that take positional arguments (e.g. truenas start <service>) scan for it
// manually since Go's flag package stops at the first positional.
func extractJSONFlag(args []string) (jsonOut bool, rest []string) {
	rest = make([]string, 0, len(args))
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
			continue
		}
		rest = append(rest, a)
	}
	return jsonOut, rest
}
