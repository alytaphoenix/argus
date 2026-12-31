package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// captureStdout runs fn with os.Stdout redirected to a pipe and returns what
// fn wrote. Dispatchers print usage and return, so no subprocess is needed.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	saved := os.Stdout
	os.Stdout = w
	read := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(r)
		read <- string(data)
	}()

	fn()

	os.Stdout = saved
	w.Close()
	out := <-read
	r.Close()
	return out
}

// Help flags arrive as args[0] and must reach the usage text instead of being
// swallowed by a subcommand default ("list", "plan").
func TestHelpFlagsPrintUsage(t *testing.T) {
	cases := []struct {
		name string
		cmd  func([]string)
		want []string
	}{
		{"stack", runStack, []string{"Usage:", "argus stack apply NAME"}},
		{"vm", runVM, []string{"Usage:", "argus vm delete"}},
		{"bootstrap", runBootstrap, []string{"Usage:", "argus bootstrap apply"}},
		{"inventory", runInventory, []string{"Usage:", "argus inventory"}},
		{"homepage", runHomepage, []string{"Usage:", "argus homepage"}},
	}

	for _, tc := range cases {
		for _, flag := range []string{"-h", "--help", "help"} {
			t.Run(tc.name+"/"+flag, func(t *testing.T) {
				out := captureStdout(t, func() { tc.cmd([]string{flag}) })
				for _, want := range tc.want {
					if !strings.Contains(out, want) {
						t.Errorf("%s %s printed %q, want it to contain %q",
							tc.name, flag, out, want)
					}
				}
			})
		}
	}
}

// Help after the subcommand must reach the curated per-subcommand usage, not
// the flag package's stderr output and never a positional argument (the old
// `truenas start --help` tried to start a service named "--help").
func TestSubcommandHelp(t *testing.T) {
	cases := []struct {
		name string
		cmd  func([]string)
		args []string
		want string
	}{
		{"stack show", runStack, []string{"show", "--help"}, "argus stack show NAME"},
		{"stack apply", runStack, []string{"apply", "-h"}, "argus stack apply NAME"},
		{"stack init", runStack, []string{"init", "--help"}, "argus stack init NAME"},
		{"stack list", runStack, []string{"list", "--help"}, "argus stack list"},
		{"vm list", runVM, []string{"list", "--help"}, "argus vm list"},
		{"vm delete", runVM, []string{"delete", "--help"}, "argus vm delete --vmid"},
		{"bootstrap plan", runBootstrap, []string{"plan", "--help"}, "argus bootstrap plan"},
		{"bootstrap apply", runBootstrap, []string{"apply", "--help"}, "argus bootstrap apply"},
		{"bootstrap status", runBootstrap, []string{"status", "--help"}, "argus bootstrap status"},
		{"bootstrap formulas", runBootstrap, []string{"formulas", "--help"}, "argus bootstrap formulas"},
		{"truenas start", runTrueNASCLI, []string{"start", "--help"}, "argus truenas start <service>"},
		{"truenas ds-create", runTrueNASCLI, []string{"ds-create", "-h"}, "argus truenas ds-create <name>"},
		{"inventory", runInventory, []string{"--help"}, "argus inventory [--out FILE]"},
		{"homepage", runHomepage, []string{"--help"}, "argus homepage [--listen ADDR]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := captureStdout(t, func() { tc.cmd(tc.args) })
			if !strings.Contains(out, tc.want) {
				t.Errorf("%v printed %q, want it to contain %q", tc.args, out, tc.want)
			}
		})
	}
}

// A bare `argus bootstrap` must print usage and return; it must never fall
// through to "plan", which opens an SSH connection to the Proxmox host.
func TestBareBootstrapPrintsUsage(t *testing.T) {
	out := captureStdout(t, func() { runBootstrap(nil) })
	if !strings.Contains(out, "argus bootstrap apply") {
		t.Errorf("bare bootstrap printed %q, want usage", out)
	}
}

// runExit runs fn in a subprocess and returns its exit code, so tests can
// assert on os.Exit paths without killing the test process.
func runExit(t *testing.T, fn func()) int {
	t.Helper()
	if os.Getenv("ARGUS_TEST_SUBPROCESS") == "1" {
		fn()
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run="+t.Name())
	cmd.Env = append(os.Environ(), "ARGUS_TEST_SUBPROCESS=1")
	err := cmd.Run()
	if err == nil {
		return 0
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		return exitErr.ExitCode()
	}
	t.Fatalf("subprocess: %v", err)
	return -1
}

// Flags before the subcommand used to be silently misdispatched (e.g.
// `argus bootstrap --dry-run apply` ran "plan"). They must now be rejected
// with exit code 2 before anything else happens.
func TestLeadingFlagsRejected(t *testing.T) {
	cases := []struct {
		name string
		fn   func()
	}{
		{"bootstrap", func() { runBootstrap([]string{"--dry-run", "apply"}) }},
		{"stack", func() { runStack([]string{"--json", "show", "foo"}) }},
		{"vm", func() { runVM([]string{"--node", "pve", "list"}) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if code := runExit(t, tc.fn); code != 2 {
				t.Errorf("exit code = %d, want 2", code)
			}
		})
	}
}

// No-argument truenas subcommands must reject extra arguments instead of
// silently ignoring them.
func TestTrueNASRejectsExtraArgs(t *testing.T) {
	code := runExit(t, func() { runTrueNASCLI([]string{"status", "bogus"}) })
	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
}

// Unknown subcommands keep the exit-2 usage-error convention.
func TestUnknownSubcommandExit2(t *testing.T) {
	cases := []struct {
		name string
		fn   func()
	}{
		{"stack", func() { runStack([]string{"frobnicate"}) }},
		{"vm", func() { runVM([]string{"frobnicate"}) }},
		{"bootstrap", func() { runBootstrap([]string{"frobnicate"}) }},
		{"truenas", func() { runTrueNASCLI([]string{"frobnicate"}) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if code := runExit(t, tc.fn); code != 2 {
				t.Errorf("exit code = %d, want 2", code)
			}
		})
	}
}

// Alternative truenas command spellings resolve to the canonical command,
// including for help output.
func TestTrueNASCLIAliases(t *testing.T) {
	cases := []struct {
		alias string
		want  string
	}{
		{"dataset-list", "argus truenas datasets"},
		{"dataset-create", "argus truenas ds-create"},
		{"dataset-delete", "argus truenas ds-delete"},
		{"share-list", "argus truenas nfs-list"},
		{"share-create", "argus truenas nfs-create"},
		{"share-delete", "argus truenas nfs-delete"},
		{"ls", "argus truenas datasets"},
	}
	for _, tc := range cases {
		t.Run(tc.alias, func(t *testing.T) {
			out := captureStdout(t, func() { runTrueNASCLI([]string{tc.alias, "--help"}) })
			if !strings.Contains(out, tc.want) {
				t.Errorf("alias %q help = %q, want it to contain %q", tc.alias, out, tc.want)
			}
		})
	}
}

func TestExtractJSONFlag(t *testing.T) {
	jsonOut, rest := extractJSONFlag([]string{"--json", "mypool/data"})
	if !jsonOut || len(rest) != 1 || rest[0] != "mypool/data" {
		t.Errorf("extractJSONFlag = %v, %v — want true, [mypool/data]", jsonOut, rest)
	}
	jsonOut, rest = extractJSONFlag([]string{"nfs"})
	if jsonOut || len(rest) != 1 {
		t.Errorf("extractJSONFlag without flag = %v, %v — want false, [nfs]", jsonOut, rest)
	}
}

// Config errors in CLI paths must point at the fix.
func TestConfigErrorHint(t *testing.T) {
	err := configErrorHint(fmt.Errorf("PROXMOX_HOST not set"))
	if !strings.Contains(err.Error(), "argus config") {
		t.Errorf("configErrorHint = %q, want it to mention argus config", err)
	}
}
