// genkeybindings regenerates docs/KEYBINDINGS.md from the ui package's help
// tables. Run via: go generate ./ui
package main

import (
	"fmt"
	"os"

	"github.com/alytaphoenix/argus/ui"
)

func main() {
	// go generate runs with the working directory set to the ui package.
	out := ui.KeybindingsMarkdown()
	if err := os.WriteFile("../docs/KEYBINDINGS.md", []byte(out), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "genkeybindings:", err)
		os.Exit(1)
	}
	fmt.Println("wrote docs/KEYBINDINGS.md")
}
