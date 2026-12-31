package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/sshkey"
)

// saltSSHKeysDistributedMsg reports the outcome of pushing the argus SSH
// pubkey to the online minions.
type saltSSHKeysDistributedMsg struct {
	notice string
	err    error
}

// argusPublicKey reads the canonical public key of the argus-managed
// cloud-init keypair (~/.ssh/argus_ed25519.pub).
func argusPublicKey() (string, error) {
	privPath, err := sshkey.DefaultPrivateKeyPath()
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(privPath + ".pub")
	if err != nil {
		return "", fmt.Errorf("read %s.pub: %w", privPath, err)
	}
	return sshkey.NormalizePublicKeys(string(raw))
}

// sshUser returns the account the pubkey is installed for.
func (m SaltModel) sshUser() string {
	if u := strings.TrimSpace(m.cfg.Globals.SSHUser); u != "" {
		return u
	}
	if u := strings.TrimSpace(m.cfg.Defaults.SSHUser); u != "" {
		return u
	}
	return "root"
}

// onlineCount returns how many minions are currently online.
func (m SaltModel) onlineCount() int {
	n := 0
	for _, minion := range m.minions {
		if minion.Online {
			n++
		}
	}
	return n
}

// doDistributeSSHKey pushes the argus pubkey to every online minion's
// authorized_keys (idempotently) via Salt cmd.run.
func (m SaltModel) doDistributeSSHKey() tea.Cmd {
	client := m.client
	minions := m.minions
	user := m.sshUser()
	return func() tea.Msg {
		pub, err := argusPublicKey()
		if err != nil {
			return saltSSHKeysDistributedMsg{err: err}
		}
		cmd, err := sshkey.AuthorizedKeysCommand(pub, user)
		if err != nil {
			return saltSSHKeysDistributedMsg{err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()

		var failed []string
		ok := 0
		for _, minion := range minions {
			if !minion.Online {
				continue
			}
			if _, err := client.RunCmd(ctx, minion.ID, cmd); err != nil {
				failed = append(failed, minion.ID+": "+err.Error())
				continue
			}
			ok++
		}
		if len(failed) > 0 {
			return saltSSHKeysDistributedMsg{
				err: fmt.Errorf("pubkey installed on %d minion(s), failed on %d: %s",
					ok, len(failed), strings.Join(failed, "; ")),
			}
		}
		if ok == 0 {
			return saltSSHKeysDistributedMsg{err: fmt.Errorf("no online minions to distribute to")}
		}
		return saltSSHKeysDistributedMsg{
			notice: fmt.Sprintf("argus pubkey installed for %q on %d minion(s)", user, ok),
		}
	}
}
