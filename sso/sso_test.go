package sso

import (
	"strings"
	"testing"
)

func TestGeneratePassword(t *testing.T) {
	pw := GeneratePassword(20)
	if len(pw) != 20 {
		t.Fatalf("expected length 20, got %d", len(pw))
	}
	// Check no ambiguous characters
	for _, c := range pw {
		if strings.ContainsRune("0O1lI", c) {
			t.Fatalf("password contains ambiguous character %q: %s", c, pw)
		}
	}
	// Two calls should produce different passwords
	pw2 := GeneratePassword(20)
	if pw == pw2 {
		t.Fatal("two generated passwords are identical")
	}
}

func TestGeneratePasswordMinLength(t *testing.T) {
	pw := GeneratePassword(4) // below minimum
	if len(pw) < 12 {
		t.Fatalf("expected minimum length 12, got %d", len(pw))
	}
}

func TestValidateUsername(t *testing.T) {
	valid := []string{"admin", "alice", "bob_smith", "user-1", "a"}
	for _, name := range valid {
		if err := ValidateUsername(name); err != nil {
			t.Errorf("expected %q to be valid: %v", name, err)
		}
	}
	invalid := []string{"", "Admin", "1admin", "admin@example.com", "admin user", "-admin", "admin!"}
	for _, name := range invalid {
		if err := ValidateUsername(name); err == nil {
			t.Errorf("expected %q to be invalid", name)
		}
	}
}

func TestParseUsersDB(t *testing.T) {
	content := `users:
  admin:
    displayname: Argus Admin
    email: admin@phoenix.arpa
    password: "$argon2id$v=19$m=65536,t=3,p=4$abc$def"
    groups:
      - admins
      - dev
  alice:
    displayname: Alice
    email: alice@phoenix.arpa
    password: "$argon2id$v=19$m=65536,t=3,p=4$xyz$123"
    groups:
      - dev
`
	users, err := ParseUsersDB(content)
	if err != nil {
		t.Fatalf("ParseUsersDB: %v", err)
	}
	if len(users) != 2 {
		t.Fatalf("expected 2 users, got %d", len(users))
	}

	var admin, alice *User
	for i := range users {
		switch users[i].Username {
		case "admin":
			admin = &users[i]
		case "alice":
			alice = &users[i]
		}
	}
	if admin == nil {
		t.Fatal("admin user not found")
	}
	if admin.DisplayName != "Argus Admin" {
		t.Errorf("admin displayname: got %q", admin.DisplayName)
	}
	if admin.Email != "admin@phoenix.arpa" {
		t.Errorf("admin email: got %q", admin.Email)
	}
	if len(admin.Groups) != 2 {
		t.Errorf("admin groups: got %v", admin.Groups)
	}
	if alice == nil {
		t.Fatal("alice user not found")
	}
}

func TestParseUsersDBEmpty(t *testing.T) {
	users, err := ParseUsersDB("users: {}\n")
	if err != nil {
		t.Fatalf("ParseUsersDB: %v", err)
	}
	if len(users) != 0 {
		t.Fatalf("expected 0 users, got %d", len(users))
	}
}

func TestRenderUsersDBRoundTrip(t *testing.T) {
	original := []User{
		{
			Username:    "admin",
			DisplayName: "Argus Admin",
			Email:       "admin@phoenix.arpa",
			Password:    "$argon2id$v=19$m=65536,t=3,p=4$abc$def",
			Groups:      []string{"admins", "dev"},
		},
		{
			Username:    "alice",
			DisplayName: "Alice",
			Email:       "alice@phoenix.arpa",
			Password:    "$argon2id$v=19$m=65536,t=3,p=4$xyz$123",
			Groups:      []string{"dev"},
		},
	}

	rendered := RenderUsersDB(original)
	if !strings.Contains(rendered, "Managed by argus") {
		t.Error("rendered output missing header")
	}

	parsed, err := ParseUsersDB(rendered)
	if err != nil {
		t.Fatalf("ParseUsersDB(rendered): %v", err)
	}
	if len(parsed) != len(original) {
		t.Fatalf("round-trip: expected %d users, got %d", len(original), len(parsed))
	}
	for _, orig := range original {
		found := false
		for _, p := range parsed {
			if p.Username == orig.Username {
				found = true
				if p.DisplayName != orig.DisplayName {
					t.Errorf("user %s displayname: got %q, want %q", orig.Username, p.DisplayName, orig.DisplayName)
				}
				if p.Email != orig.Email {
					t.Errorf("user %s email: got %q, want %q", orig.Username, p.Email, orig.Email)
				}
				if p.Password != orig.Password {
					t.Errorf("user %s password hash mismatch", orig.Username)
				}
			}
		}
		if !found {
			t.Errorf("user %s missing after round-trip", orig.Username)
		}
	}
}

func TestStripMinionPrefix(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"proxmox: hello world", "hello world"},
		{"phoenix-edge: some output", "some output"},
		{"no prefix here", "no prefix here"},
		{"a: b", "b"},
		{"verylongminionnamethatiswaytoolong: output", "verylongminionnamethatiswaytoolong: output"}, // >20 chars, no strip
	}
	for _, tt := range tests {
		got := stripMinionPrefix(tt.input)
		if got != tt.want {
			t.Errorf("stripMinionPrefix(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}
