package stack

import (
	"strings"
	"testing"
)

// vpnStack is a VPN sidecar plus a container that shares its namespace; the
// port lives on the namespace owner because docker-compose refuses port
// publishing on a joining container.
func vpnStack() Definition {
	def := Definition{
		Name:        "vpntest",
		Target:      "minion",
		InstallRoot: "/opt/argus/vpntest",
		PUID:        1000,
		PGID:        1000,
		Timezone:    "UTC",
		Services: []Service{
			{
				ID:         "mullvad",
				Name:       "Mullvad",
				Image:      "qmcgaw/gluetun:latest",
				Port:       8080,
				ConfigPath: "/opt/argus/vpntest/mullvad/config",
				CapAdd:     []string{"NET_ADMIN"},
				Devices:    []string{"/dev/net/tun"},
				Env:        map[string]string{"VPN_SERVICE_PROVIDER": "mullvad"},
			},
			{
				ID:          "client",
				Name:        "Client",
				Image:       "lscr.io/linuxserver/qbittorrent:latest",
				ConfigPath:  "/opt/argus/vpntest/client/config",
				NetworkMode: "service:mullvad",
				HealthPath:  "",
			},
		},
	}
	return def.Normalized()
}

func TestNetworkModeValidation(t *testing.T) {
	cases := []struct {
		name  string
		mode  string
		port  int
		probe string
		want  string
	}{
		{"empty is unset", "", 8090, "", ""},
		{"host", "host", 0, "", ""},
		{"bridge", "bridge", 0, "", ""},
		{"service with a known owner", "service:mullvad", 0, "", ""},
		{"malformed", "container:mullvad", 0, "", "must be host, none, bridge, or service:<id>"},
		{"service without id", "service:", 0, "", "must be host, none, bridge, or service:<id>"},
		{"self reference", "service:client", 0, "", "cannot reference the service itself"},
		{"unknown owner", "service:ghost", 0, "", `references unknown service "ghost"`},
		{"port on a joining container", "service:mullvad", 8090, "", "docker-compose rejects port publishing"},
		{"health path on a joining container", "service:mullvad", 0, "/health", "probe \"mullvad\""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			def := vpnStack()
			def.Services[1].NetworkMode = tc.mode
			def.Services[1].Port = tc.port
			def.Services[1].HealthPath = tc.probe
			err := def.Validate()
			if tc.want == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestCapabilityAndDeviceValidation(t *testing.T) {
	cases := []struct {
		label   string
		field   string
		value   string
		wantErr bool
	}{
		{"capability upper case", "cap", "NET_ADMIN", false},
		{"capability with digits", "cap", "SYS_MODULE2", false},
		{"capability lower case", "cap", "net_admin", true},
		{"capability with CAP_ prefix", "cap", "CAP_NET_ADMIN", false},
		{"capability empty", "cap", "", true},
		{"device host path", "dev", "/dev/net/tun", false},
		{"device mapping", "dev", "/dev/net/tun:/dev/net/tun", false},
		{"device relative", "dev", "dev/net/tun", true},
		{"device relative container", "dev", "/dev/net/tun:dev/net/tun", true},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			def := vpnStack()
			if tc.field == "cap" {
				def.Services[0].CapAdd = []string{tc.value}
			} else {
				def.Services[0].Devices = []string{tc.value}
			}
			err := def.Validate()
			if tc.wantErr && err == nil {
				t.Fatalf("Validate() accepted %s %q", tc.field, tc.value)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestComposeRendersNamespaceAndPrivileges(t *testing.T) {
	compose := vpnStack().Compose()
	for _, want := range []string{
		"    network_mode: \"service:mullvad\"\n",
		"    cap_add:\n      - \"NET_ADMIN\"\n",
		"    devices:\n      - \"/dev/net/tun\"\n",
	} {
		if !strings.Contains(compose, want) {
			t.Fatalf("compose missing %q:\n%s", want, compose)
		}
	}

	// The joining service publishes nothing; its owner carries the port exactly once.
	if n := strings.Count(compose, `"8080:8080"`); n != 1 {
		t.Fatalf("8080 published %d times, want 1:\n%s", n, compose)
	}
}

func TestKeychainEnvResolution(t *testing.T) {
	stub := map[string]string{"mullvad_wg_private_key": "wOEI9rqqbDwnN8/Bpp22sVz48T71vJfYmFWujulwUU="}
	lookup := func(item string) (string, bool) {
		value, ok := stub[item]
		return value, ok
	}

	def := vpnStack()
	def.Services[0].Env["WIREGUARD_PRIVATE_KEY"] = SecretRefPrefix + "mullvad_wg_private_key"

	if err := def.ValidateWith(lookup); err != nil {
		t.Fatalf("ValidateWith() = %v, want the reference to resolve", err)
	}

	resolved, err := def.ResolvedWith(lookup)
	if err != nil {
		t.Fatalf("Resolved() = %v", err)
	}
	if got := resolved.Services[0].Env["WIREGUARD_PRIVATE_KEY"]; got != stub["mullvad_wg_private_key"] {
		t.Fatalf("resolved env = %q, want the keychain value", got)
	}
	if got := def.Services[0].Env["WIREGUARD_PRIVATE_KEY"]; got != SecretRefPrefix+"mullvad_wg_private_key" {
		t.Fatalf("source definition leaked a resolved secret: %q", got)
	}
	if compose := resolved.Compose(); !strings.Contains(compose, "WIREGUARD_PRIVATE_KEY: "+`"wOEI9rqqbDwnN8/Bpp22sVz48T71vJfYmFWujulwUU="`) {
		t.Fatalf("resolved compose is missing the secret:\n%s", compose)
	}
	if compose := def.Compose(); strings.Contains(compose, "wOEI9rqqbDwnN8") {
		t.Fatalf("unresolved compose must not contain the secret:\n%s", compose)
	}
}

func TestKeychainEnvMissingItemFailsValidation(t *testing.T) {
	lookup := func(string) (string, bool) { return "", false }

	def := vpnStack()
	def.Services[0].Env["WIREGUARD_PRIVATE_KEY"] = SecretRefPrefix + "absent_item"

	err := def.ValidateWith(lookup)
	if err == nil || !strings.Contains(err.Error(), `keychain item "absent_item" not found`) {
		t.Fatalf("ValidateWith() = %v, want it to name the missing keychain item", err)
	}
	if _, resErr := def.ResolvedWith(lookup); resErr == nil {
		t.Fatal("ResolvedWith() = nil error, want it to refuse a missing item")
	}
}
