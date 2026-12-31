package sshkey

import (
	"fmt"
	"regexp"
	"strings"
)

// validUser matches POSIX-friendly account names for the distribution target.
var validUser = regexp.MustCompile(`^[a-z_][a-z0-9_-]*$`)

// AuthorizedKeysCommand builds the idempotent remote shell command that
// appends pubkey to user's ~/.ssh/authorized_keys on a minion (run as root
// via Salt). The key is added only when not already present, and ownership
// and permissions are enforced. The pubkey must be a single canonical key
// (see NormalizePublicKeys); user must be a plain account name.
func AuthorizedKeysCommand(pubkey, user string) (string, error) {
	key, err := singleKey(pubkey)
	if err != nil {
		return "", err
	}
	if !validUser.MatchString(user) {
		return "", fmt.Errorf("invalid ssh user %q", user)
	}
	// Single-quoted values: the canonical key form ("<type> <base64>") and a
	// validated account name cannot contain single quotes.
	return fmt.Sprintf(`set -e; home=$(getent passwd '%s' | cut -d: -f6); [ -n "$home" ] || { echo "no such user: %s" >&2; exit 1; }; mkdir -p "$home/.ssh"; chmod 700 "$home/.ssh"; touch "$home/.ssh/authorized_keys"; chmod 600 "$home/.ssh/authorized_keys"; chown -R '%s' "$home/.ssh"; grep -qF '%s' "$home/.ssh/authorized_keys" || echo '%s' >> "$home/.ssh/authorized_keys"`,
		user, user, user, key, key), nil
}

// RemoveAuthorizedKeyCommand builds the remote shell command that removes
// pubkey from user's authorized_keys (used when rotating keys).
func RemoveAuthorizedKeyCommand(pubkey, user string) (string, error) {
	key, err := singleKey(pubkey)
	if err != nil {
		return "", err
	}
	if !validUser.MatchString(user) {
		return "", fmt.Errorf("invalid ssh user %q", user)
	}
	return fmt.Sprintf(`set -e; home=$(getent passwd '%s' | cut -d: -f6); [ -n "$home" ] || { echo "no such user: %s" >&2; exit 1; }; [ -f "$home/.ssh/authorized_keys" ] && sed -i '\|%s|d' "$home/.ssh/authorized_keys" || true`,
		user, user, key), nil
}

// singleKey normalizes pubkey and requires exactly one key line.
func singleKey(pubkey string) (string, error) {
	canonical, err := NormalizePublicKeys(pubkey)
	if err != nil {
		return "", err
	}
	if strings.Contains(canonical, "\n") {
		return "", fmt.Errorf("expected a single public key, got %d", strings.Count(canonical, "\n")+1)
	}
	return canonical, nil
}
