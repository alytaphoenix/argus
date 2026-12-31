package sso

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"

	"github.com/alytaphoenix/argus/api"
	"gopkg.in/yaml.v3"
)

// User represents one entry in Authelia's file-based user database.
type User struct {
	Username    string   `yaml:"-"`
	DisplayName string   `yaml:"displayname"`
	Email       string   `yaml:"email"`
	Password    string   `yaml:"password"`
	Groups      []string `yaml:"groups"`
	Disabled    bool     `yaml:"disabled"`
}

// usersFile mirrors the structure of /etc/authelia/users_database.yml.
type usersFile struct {
	Users map[string]User `yaml:"users"`
}

// DefaultUsersPath is where the authelia formula writes the user database.
const DefaultUsersPath = "/etc/authelia/users_database.yml"

// DefaultNode returns the minion that runs Authelia. In the standard argus
// deployment Authelia runs on the salt master minion alongside Traefik.
const DefaultContainer = "authelia"

// GeneratePassword returns a cryptographically secure random password of
// the given length, using only unambiguous characters (no 0/O, 1/l/I, etc.).
func GeneratePassword(length int) string {
	if length < 12 {
		length = 20
	}
	const charset = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKMNPQRSTUVWXYZ23456789"
	b := make([]byte, length)
	random := make([]byte, length)
	if _, err := rand.Read(random); err != nil {
		panic("crypto/rand: " + err.Error())
	}
	for i := range b {
		b[i] = charset[int(random[i])%len(charset)]
	}
	return string(b)
}

// ParseUsersDB parses the YAML content of an Authelia users_database.yml.
func ParseUsersDB(content string) ([]User, error) {
	var f usersFile
	if err := yaml.Unmarshal([]byte(content), &f); err != nil {
		return nil, fmt.Errorf("parse users database: %w", err)
	}
	users := make([]User, 0, len(f.Users))
	for name, u := range f.Users {
		u.Username = name
		users = append(users, u)
	}
	return users, nil
}

// RenderUsersDB renders users back to users_database.yml YAML content.
func RenderUsersDB(users []User) string {
	f := usersFile{Users: make(map[string]User, len(users))}
	for _, u := range users {
		entry := u
		entry.Username = ""
		f.Users[u.Username] = entry
	}
	out, err := yaml.Marshal(&f)
	if err != nil {
		return "users: {}\n"
	}
	header := "# Managed by argus — Authelia file-based user database.\n" +
		"# Edit via: argus sso users / argus sso passwd <user>\n"
	return header + string(out)
}

// validUsername reports whether name is safe to use as an Authelia username
// and as a keychain account name.
var validUsername = regexp.MustCompile(`^[a-z_][a-z0-9_-]*$`)

// ValidateUsername checks a username for safe use in the user database.
func ValidateUsername(name string) error {
	if !validUsername.MatchString(name) {
		return fmt.Errorf("invalid username %q: must match %s", name, validUsername)
	}
	return nil
}

// ── Salt-backed operations ──────────────────────────────────────────────────

// stripMinionPrefix removes the "<minion>: " prefix salt adds to cmd.run output.
func stripMinionPrefix(out string) string {
	if idx := strings.Index(out, ": "); idx > 0 && idx < 20 {
		return out[idx+2:]
	}
	return out
}

// readUsersFile reads and parses the users database from the target minion.
func readUsersFile(ctx context.Context, salt *api.SaltClient, node, path string) ([]User, error) {
	out, err := salt.RunCmd(ctx, node, "cat "+path+" 2>/dev/null")
	if err != nil {
		return nil, fmt.Errorf("read %s on %s: %w", path, node, err)
	}
	out = stripMinionPrefix(out)
	if strings.TrimSpace(out) == "" {
		return nil, fmt.Errorf("users database %s is empty or missing on %s", path, node)
	}
	return ParseUsersDB(out)
}

// writeUsersFile writes the users database to the target minion and restarts
// Authelia so the change takes effect.
func writeUsersFile(ctx context.Context, salt *api.SaltClient, node, path string, users []User) error {
	content := RenderUsersDB(users)
	encoded := base64.StdEncoding.EncodeToString([]byte(content))
	cmd := fmt.Sprintf("echo '%s' | base64 -d > %s && chmod 600 %s", encoded, path, path)
	if _, err := salt.RunCmd(ctx, node, cmd); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if _, err := salt.RunCmd(ctx, node, "docker restart "+DefaultContainer); err != nil {
		return fmt.Errorf("restart authelia: %w", err)
	}
	return nil
}

// ListUsers returns all users from the Authelia user database on the node.
func ListUsers(ctx context.Context, salt *api.SaltClient, node, path string) ([]User, error) {
	if path == "" {
		path = DefaultUsersPath
	}
	return readUsersFile(ctx, salt, node, path)
}

// HashPassword generates an argon2id hash of password using the Authelia
// container on the target node.
func HashPassword(ctx context.Context, salt *api.SaltClient, node, password string) (string, error) {
	// Single-quote escaping: passwords are generated from a safe charset, but
	// user-supplied passwords could contain quotes.
	safe := strings.ReplaceAll(password, `'`, `'\''`)
	cmd := fmt.Sprintf("docker exec %s authelia crypto hash generate argon2 --password '%s' 2>/dev/null | grep '^Digest:' | cut -d' ' -f2",
		DefaultContainer, safe)
	out, err := salt.RunCmd(ctx, node, cmd)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	hash := strings.TrimSpace(stripMinionPrefix(out))
	if !strings.HasPrefix(hash, "$argon2") {
		// Container may be restarting; fall back to a one-off container.
		cmd = fmt.Sprintf("docker run --rm authelia/authelia:4.39.28 authelia crypto hash generate argon2 --password '%s' 2>/dev/null | grep '^Digest:' | cut -d' ' -f2", safe)
		out, err = salt.RunCmd(ctx, node, cmd)
		if err != nil {
			return "", fmt.Errorf("hash password (fallback): %w", err)
		}
		hash = strings.TrimSpace(stripMinionPrefix(out))
	}
	if !strings.HasPrefix(hash, "$argon2") {
		return "", fmt.Errorf("unexpected hash output: %q", hash)
	}
	return hash, nil
}

// SetPassword resets a user's password. Returns the new plaintext password
// (caller is responsible for storing it securely, e.g. in the keychain).
func SetPassword(ctx context.Context, salt *api.SaltClient, node, path, username string, password string) error {
	if err := ValidateUsername(username); err != nil {
		return err
	}
	if path == "" {
		path = DefaultUsersPath
	}
	users, err := readUsersFile(ctx, salt, node, path)
	if err != nil {
		return err
	}
	found := false
	for i := range users {
		if users[i].Username == username {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("user %q not found in %s on %s", username, path, node)
	}
	hash, err := HashPassword(ctx, salt, node, password)
	if err != nil {
		return err
	}
	for i := range users {
		if users[i].Username == username {
			users[i].Password = hash
		}
	}
	return writeUsersFile(ctx, salt, node, path, users)
}

// AddUser adds a new user with the given password. Returns error if the user
// already exists.
func AddUser(ctx context.Context, salt *api.SaltClient, node, path string, user User, password string) error {
	if err := ValidateUsername(user.Username); err != nil {
		return err
	}
	if path == "" {
		path = DefaultUsersPath
	}
	users, err := readUsersFile(ctx, salt, node, path)
	if err != nil {
		return err
	}
	for _, u := range users {
		if u.Username == user.Username {
			return fmt.Errorf("user %q already exists", user.Username)
		}
	}
	hash, err := HashPassword(ctx, salt, node, password)
	if err != nil {
		return err
	}
	user.Password = hash
	if len(user.Groups) == 0 {
		user.Groups = []string{"dev"}
	}
	users = append(users, user)
	return writeUsersFile(ctx, salt, node, path, users)
}

// RemoveUser removes a user from the database.
func RemoveUser(ctx context.Context, salt *api.SaltClient, node, path, username string) error {
	if path == "" {
		path = DefaultUsersPath
	}
	users, err := readUsersFile(ctx, salt, node, path)
	if err != nil {
		return err
	}
	filtered := make([]User, 0, len(users))
	found := false
	for _, u := range users {
		if u.Username == username {
			found = true
			continue
		}
		filtered = append(filtered, u)
	}
	if !found {
		return fmt.Errorf("user %q not found", username)
	}
	if len(filtered) == 0 {
		return fmt.Errorf("refusing to remove the last user — Authelia requires at least one")
	}
	return writeUsersFile(ctx, salt, node, path, filtered)
}
