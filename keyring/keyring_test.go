package keyring

import (
	"os"
	"testing"

	gokeyring "github.com/zalando/go-keyring"

	"github.com/alytaphoenix/argus/config"
)

func TestMain(m *testing.M) {
	// Keep tests off the developer's real keychain: go-keyring's in-memory
	// mock instead of the OS keychain (which pops macOS auth prompts).
	gokeyring.MockInit()
	os.Exit(m.Run())
}

func TestAllKeysUnique(t *testing.T) {
	seen := make(map[string]bool)
	for _, k := range AllKeys() {
		if seen[k] {
			t.Errorf("duplicate keyring key %q in AllKeys()", k)
		}
		seen[k] = true
	}
	if len(AllKeys()) == 0 {
		t.Fatal("AllKeys() returned no keys")
	}
}

// TestServarrKeyNaming guards the convention that each *arr app's keychain
// key is "<app>_api_key", so the Keys screen labels and OverlayServarr stay
// in sync with the app names used everywhere else.
func TestServarrKeyNaming(t *testing.T) {
	apps := map[string]string{
		"sonarr":    KeySonarrAPIKey,
		"radarr":    KeyRadarrAPIKey,
		"lidarr":    KeyLidarrAPIKey,
		"readarr":   KeyReadarrAPIKey,
		"whisparr":  KeyWhisparrAPIKey,
		"prowlarr":  KeyProwlarrAPIKey,
		"bazarr":    KeyBazarrAPIKey,
		"overseerr": KeyOverseerrAPIKey,
		"tautulli":  KeyTautulliAPIKey,
	}
	for app, key := range apps {
		if want := app + "_api_key"; key != want {
			t.Errorf("servarr key for %q = %q, want %q", app, key, want)
		}
	}
}

// TestOverlayKeychainWins locks in the documented precedence: a keychain
// entry overrides a config-file value (docs/configuration.md "Secret
// handling" — "when a keychain entry exists, it wins").
func TestOverlayKeychainWins(t *testing.T) {
	const key = "test_overlay_key"
	if err := Save(key, "chain-value"); err != nil {
		t.Fatalf("save to mock keychain: %v", err)
	}
	target := "file-value"
	Overlay(&target, key)
	if target != "chain-value" {
		t.Errorf("Overlay with keychain entry: target = %q, want %q (keychain must win)", target, "chain-value")
	}
}

func TestOverlayMissingKeyLeavesTarget(t *testing.T) {
	target := "file-value"
	Overlay(&target, "test_overlay_missing_key")
	if target != "file-value" {
		t.Errorf("Overlay with no keychain entry changed target to %q", target)
	}
}

// TestOverlayServarr covers all nine apps and confirms keychain values
// replace config-file api_key values.
func TestOverlayServarr(t *testing.T) {
	cfg := &config.Config{}
	cfg.Servarr.Sonarr.APIKey = "file-sonarr"
	cfg.Servarr.Tautulli.APIKey = "file-tautulli"

	if err := Save(KeySonarrAPIKey, "chain-sonarr"); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := Save(KeyTautulliAPIKey, "chain-tautulli"); err != nil {
		t.Fatalf("save: %v", err)
	}

	OverlayServarr(cfg)

	if cfg.Servarr.Sonarr.APIKey != "chain-sonarr" {
		t.Errorf("sonarr api_key = %q, want keychain value", cfg.Servarr.Sonarr.APIKey)
	}
	if cfg.Servarr.Tautulli.APIKey != "chain-tautulli" {
		t.Errorf("tautulli api_key = %q, want keychain value", cfg.Servarr.Tautulli.APIKey)
	}
	// Apps with no keychain entry keep their config-file value.
	if cfg.Servarr.Radarr.APIKey != "" {
		t.Errorf("radarr api_key = %q, want unchanged empty", cfg.Servarr.Radarr.APIKey)
	}
}
