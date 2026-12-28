package sshkey

import (
	"strings"
	"testing"
)

func TestAuthorizedKeysCommand(t *testing.T) {
	pub := testKey(t)
	cmd, err := AuthorizedKeysCommand(pub, "admin")
	if err != nil {
		t.Fatalf("AuthorizedKeysCommand: %v", err)
	}
	for _, want := range []string{
		"getent passwd 'admin'",
		`mkdir -p "$home/.ssh"`,
		`chmod 700 "$home/.ssh"`,
		`chmod 600 "$home/.ssh/authorized_keys"`,
		`chown -R 'admin' "$home/.ssh"`,
		"grep -qF '" + pub + "'",
		"|| echo '" + pub + "'",
		`>> "$home/.ssh/authorized_keys"`,
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("command missing %q:\n%s", want, cmd)
		}
	}
	// Idempotent guard present: grep before append.
	if strings.Index(cmd, "grep -qF") > strings.Index(cmd, "|| echo") {
		t.Error("grep guard must precede the append")
	}
}

func TestAuthorizedKeysCommandStripsComment(t *testing.T) {
	// Inline comments are dropped by NormalizePublicKeys; the distributed
	// line must be the canonical "<type> <blob>" form.
	pub := testKey(t) + " argus@test"
	cmd, err := AuthorizedKeysCommand(pub, "root")
	if err != nil {
		t.Fatalf("AuthorizedKeysCommand: %v", err)
	}
	if strings.Contains(cmd, "argus@test") {
		t.Errorf("comment must not be distributed:\n%s", cmd)
	}
}

func TestAuthorizedKeysCommandRejectsBadInput(t *testing.T) {
	pub := testKey(t)
	if _, err := AuthorizedKeysCommand(pub, "root; rm -rf /"); err == nil {
		t.Error("shell metacharacters in user must be rejected")
	}
	if _, err := AuthorizedKeysCommand(pub, "Root"); err == nil {
		t.Error("uppercase user must be rejected")
	}
	if _, err := AuthorizedKeysCommand("not-a-key", "root"); err == nil {
		t.Error("malformed key must be rejected")
	}
	if _, err := AuthorizedKeysCommand(pub+"\n"+pub, "root"); err == nil {
		t.Error("multiple keys must be rejected")
	}
	if _, err := AuthorizedKeysCommand("", "root"); err == nil {
		t.Error("empty key must be rejected")
	}
}

func TestRemoveAuthorizedKeyCommand(t *testing.T) {
	pub := testKey(t)
	cmd, err := RemoveAuthorizedKeyCommand(pub, "admin")
	if err != nil {
		t.Fatalf("RemoveAuthorizedKeyCommand: %v", err)
	}
	if !strings.Contains(cmd, "sed -i") || !strings.Contains(cmd, "|d'") {
		t.Errorf("remove command should sed-delete the key line:\n%s", cmd)
	}
	if !strings.Contains(cmd, pub) {
		t.Error("remove command must target the canonical key")
	}
	if _, err := RemoveAuthorizedKeyCommand(pub, "bad;user"); err == nil {
		t.Error("invalid user must be rejected")
	}
}
