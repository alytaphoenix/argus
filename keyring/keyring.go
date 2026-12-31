package keyring

import (
	"github.com/alytaphoenix/argus/config"
	"github.com/zalando/go-keyring"
)

const service = "argus"

// legacyService is the pre-rename Keychain service name. Load transparently
// falls back to it and migrates matching entries forward, so existing
// ratataskr installs don't lose stored credentials across the rename.
const legacyService = "ratataskr"

// Credential keys stored under the "argus" service.
const (
	KeyProxmoxSecret   = "proxmox_secret"
	KeyProxmoxPassword = "proxmox_password"
	KeySaltPassword    = "salt_password"
	KeyNomadToken      = "nomad_token"
	KeySSHPassword     = "ssh_password"
	KeyWazuhPassword   = "wazuh_password"
	KeyCrowdSecAPIKey  = "crowdsec_api_key"
	KeyMatchboxToken   = "matchbox_token"
	KeyTechnitiumToken = "technitium_token"
	KeyPrometheusToken = "prometheus_token"
	KeyAnthropicAPIKey = "anthropic_api_key"
	KeyTrueNASAPIKey   = "truenas_api_key"
	KeyPlexToken       = "plex_token"
	KeyHAToken         = "homeassistant_token"
	KeyLokiToken       = "loki_token"
	KeyHermesAPIKey    = "hermes_api_key"
	KeySonarrAPIKey    = "sonarr_api_key"
	KeyRadarrAPIKey    = "radarr_api_key"
	KeyLidarrAPIKey    = "lidarr_api_key"
	KeyReadarrAPIKey   = "readarr_api_key"
	KeyWhisparrAPIKey  = "whisparr_api_key"
	KeyProwlarrAPIKey  = "prowlarr_api_key"
	KeyBazarrAPIKey    = "bazarr_api_key"
	KeyOverseerrAPIKey = "overseerr_api_key"
	KeyTautulliAPIKey  = "tautulli_api_key"
	KeySSOUserPrefix   = "sso_user_" // + username, e.g. sso_user_admin
)

// AllKeys returns every global credential key stored under the argus service.
// Per-node SSH keys (SSHNodeKey) are dynamic and not included. Used by the
// Keys screen drift guard test to ensure every key is settable in the TUI.
func AllKeys() []string {
	return []string{
		KeyProxmoxSecret, KeyProxmoxPassword, KeySaltPassword, KeyNomadToken,
		KeySSHPassword, KeyWazuhPassword, KeyCrowdSecAPIKey, KeyMatchboxToken,
		KeyTechnitiumToken, KeyPrometheusToken, KeyAnthropicAPIKey, KeyTrueNASAPIKey,
		KeyPlexToken, KeyHAToken, KeyLokiToken, KeyHermesAPIKey,
		KeySonarrAPIKey, KeyRadarrAPIKey, KeyLidarrAPIKey, KeyReadarrAPIKey,
		KeyWhisparrAPIKey, KeyProwlarrAPIKey, KeyBazarrAPIKey, KeyOverseerrAPIKey,
		KeyTautulliAPIKey,
	}
}

// SSHNodeKey returns the keyring key for a per-node SSH password.
// The actual password for node "pve1" is stored as "ssh_node_pve1".
func SSHNodeKey(node string) string {
	return "ssh_node_" + node
}

// SSOUserKey returns the keyring key for an SSO user's password.
// The password for user "admin" is stored as "sso_user_admin".
// Dynamic per-user keys are not included in AllKeys (like SSHNodeKey).
func SSOUserKey(username string) string {
	return KeySSOUserPrefix + username
}

func Save(key, value string) error {
	return keyring.Set(service, key, value)
}

// Load reads key from the Keychain. If it's missing under the current
// service, it falls back to the legacy "ratataskr" service and, on a hit,
// best-effort copies the value forward so future lookups skip the fallback.
func Load(key string) (string, error) {
	v, err := keyring.Get(service, key)
	if err == nil {
		return v, nil
	}
	if v, legacyErr := keyring.Get(legacyService, key); legacyErr == nil {
		_ = keyring.Set(service, key, v)
		return v, nil
	}
	return "", err
}

func Delete(key string) error {
	return keyring.Delete(service, key)
}

// IsSet returns true if the key exists in the keychain (current or legacy service).
func IsSet(key string) bool {
	_, err := Load(key)
	return err == nil
}

// Overlay fills *target from the keychain when the key exists. Keychain
// values take priority over config-file and env values — this matches the
// documented precedence ("Config-file values are only fallbacks; when a
// keychain entry exists, it wins", docs/configuration.md) and ensures a
// stale plaintext secret in the config file cannot shadow a rotated
// keychain entry.
func Overlay(target *string, key string) {
	if v, err := Load(key); err == nil {
		*target = v
	}
}

// OverlayServarr overlays Keychain-stored API keys onto every *arr app
// config. Keychain values win over config-file api_key values (see Overlay).
func OverlayServarr(cfg *config.Config) {
	apps := []struct {
		key string
		dst *string
	}{
		{KeySonarrAPIKey, &cfg.Servarr.Sonarr.APIKey},
		{KeyRadarrAPIKey, &cfg.Servarr.Radarr.APIKey},
		{KeyLidarrAPIKey, &cfg.Servarr.Lidarr.APIKey},
		{KeyReadarrAPIKey, &cfg.Servarr.Readarr.APIKey},
		{KeyWhisparrAPIKey, &cfg.Servarr.Whisparr.APIKey},
		{KeyProwlarrAPIKey, &cfg.Servarr.Prowlarr.APIKey},
		{KeyBazarrAPIKey, &cfg.Servarr.Bazarr.APIKey},
		{KeyOverseerrAPIKey, &cfg.Servarr.Overseerr.APIKey},
		{KeyTautulliAPIKey, &cfg.Servarr.Tautulli.APIKey},
	}
	for _, a := range apps {
		Overlay(a.dst, a.key)
	}
}
