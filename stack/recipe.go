package stack

import (
	"fmt"
	"strings"
)

// RecipeMeta is the optional [recipe] table of a stack definition. It turns
// an ordinary stack file into a shareable recipe: the metadata travels with
// the file, so a recipe server (or a colleague) can see who published it and
// which version it is without a sidecar file. Renderers ignore it; only the
// recipe tooling reads it.
type RecipeMeta struct {
	Author  string   `toml:"author"`  // who published the recipe
	Version string   `toml:"version"` // recipe version, e.g. "1.2.0"
	App     string   `toml:"app"`     // optional catalog app id this recipe implements
	Tags    []string `toml:"tags"`    // searchable labels, e.g. ["media", "arr"]
	Notes   string   `toml:"notes"`   // caveats shown before installing
}

// Validate checks recipe metadata. The stack name and description already
// live at the top level of the definition, so the metadata only carries the
// sharing-specific fields.
func (m RecipeMeta) Validate() error {
	for label, value := range map[string]string{
		"author": m.Author, "version": m.Version, "app": m.App,
	} {
		if strings.ContainsAny(value, " \t\r\n\x00") {
			return fmt.Errorf("%s must be a single token without whitespace", label)
		}
	}
	for _, tag := range m.Tags {
		if err := validName(tag); err != nil {
			return fmt.Errorf("tag %q: %w", tag, err)
		}
	}
	if strings.ContainsAny(m.Notes, "\r\x00") {
		return fmt.Errorf("notes must not contain control characters")
	}
	return nil
}
