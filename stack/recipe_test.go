package stack

import (
	"strings"
	"testing"
)

const recipeStackTOML = `
name = "myrecipe"
description = "A shared test recipe"
target = "minion1"

[recipe]
author = "tester"
version = "1.0.0"
app = "sonarr"
tags = ["media", "arr"]
notes = "Mount /mnt/media first."

[[service]]
id = "app"
image = "example/app:1"
port = 8080
`

func TestDecodeRecipeMetadata(t *testing.T) {
	def, err := Decode(recipeStackTOML)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if def.Recipe == nil {
		t.Fatal("recipe metadata not decoded")
	}
	if def.Recipe.Author != "tester" || def.Recipe.Version != "1.0.0" || def.Recipe.App != "sonarr" {
		t.Errorf("meta = %+v", def.Recipe)
	}
	if len(def.Recipe.Tags) != 2 || def.Recipe.Notes == "" {
		t.Errorf("tags/notes = %v/%q", def.Recipe.Tags, def.Recipe.Notes)
	}
}

func TestRecipeMetadataRoundTrip(t *testing.T) {
	def, err := Decode(recipeStackTOML)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	encoded, err := Encode(def)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !strings.Contains(encoded, "[recipe]") {
		t.Errorf("encoded TOML lost the [recipe] table:\n%s", encoded)
	}
	decoded, err := Decode(encoded)
	if err != nil {
		t.Fatalf("re-decode: %v", err)
	}
	if decoded.Recipe == nil || decoded.Recipe.Author != "tester" {
		t.Errorf("round trip lost metadata: %+v", decoded.Recipe)
	}
}

func TestStackWithoutRecipeStillDecodes(t *testing.T) {
	def, err := Decode("name = \"plain\"\ntarget = \"m1\"\n\n[[service]]\nid = \"a\"\nimage = \"example/a:1\"\n")
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if def.Recipe != nil {
		t.Errorf("recipe should be nil, got %+v", def.Recipe)
	}
	encoded, err := Encode(def)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if strings.Contains(encoded, "[recipe]") {
		t.Error("nil recipe metadata should not be encoded")
	}
}

func TestRecipeMetadataValidation(t *testing.T) {
	for name, mutate := range map[string]func(*RecipeMeta){
		"whitespace author":  func(m *RecipeMeta) { m.Author = "bad name" },
		"whitespace version": func(m *RecipeMeta) { m.Version = "1.0 beta" },
		"bad tag":            func(m *RecipeMeta) { m.Tags = []string{"Bad Tag!"} },
		"control notes":      func(m *RecipeMeta) { m.Notes = "a\rb" },
	} {
		meta := &RecipeMeta{Author: "ok", Version: "1.0.0", Tags: []string{"ok"}}
		mutate(meta)
		if err := meta.Validate(); err == nil {
			t.Errorf("%s: should not validate", name)
		}
	}
	// Invalid metadata fails the whole stack decode.
	bad := strings.Replace(recipeStackTOML, `author = "tester"`, `author = "bad name"`, 1)
	if _, err := Decode(bad); err == nil {
		t.Error("stack with invalid recipe metadata should fail to decode")
	}
}
