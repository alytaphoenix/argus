package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alytaphoenix/argus/config"
)

func TestGuestConfigIP(t *testing.T) {
	cases := []struct {
		name     string
		guestTyp string
		config   string
		want     string
	}{
		{"qemu static ipconfig0", "qemu", `{"data":{"ipconfig0":"ip=192.168.0.105/24,gw=192.168.0.1"}}`, "192.168.0.105"},
		{"qemu second nic", "qemu", `{"data":{"ipconfig0":"ip=dhcp","ipconfig1":"ip=10.0.0.5/24"}}`, "10.0.0.5"},
		{"qemu dhcp only", "qemu", `{"data":{"ipconfig0":"ip=dhcp"}}`, ""},
		{"qemu no net config", "qemu", `{"data":{"nameserver":"1.1.1.1"}}`, ""},
		{"lxc static net0", "lxc", `{"data":{"net0":"name=eth0,ip=192.168.0.106/24,gw=192.168.0.1"}}`, "192.168.0.106"},
		{"lxc dhcp", "lxc", `{"data":{"net0":"name=eth0,ip=dhcp"}}`, ""},
		{"invalid ip ignored", "qemu", `{"data":{"ipconfig0":"ip=not-an-ip/24"}}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte(tc.config))
			}))
			defer srv.Close()
			client := NewClient(&config.Config{Host: srv.URL, TokenID: "u@pam!t", Secret: "s"})
			got := client.GuestConfigIP(context.Background(), "pve1", tc.guestTyp, 101)
			if got != tc.want {
				t.Errorf("GuestConfigIP = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGuestConfigIPUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	client := NewClient(&config.Config{Host: srv.URL, TokenID: "u@pam!t", Secret: "s"})
	if got := client.GuestConfigIP(context.Background(), "pve1", "qemu", 101); got != "" {
		t.Errorf("GuestConfigIP on error = %q, want empty", got)
	}
}
