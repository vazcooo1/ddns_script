//go:build linux

package setup

import (
	"fmt"
	"os"
	"os/user"
	"strconv"

	"github.com/vazcooo1/ddns_script/internal/config"
)

// fixSetupPermissions ensures the files setup just wrote are readable by the
// ddns service user. config.Save and state.Save use 0o600 root:root (correct
// on Windows; broken on Linux where the systemd unit runs as User=ddns).
//
//	credential (config.CredentialPath()): 0640 root:ddns
//	config (configPath):                  0640 root:ddns
//	state  (statePath):                   0600 ddns:ddns
//
// Idempotent: re-running setup chowns/chmods regardless of current state.
// Returns an error if the ddns user/group is missing (install.sh creates it).
func fixSetupPermissions(configPath, statePath string) error {
	grp, err := user.LookupGroup("ddns")
	if err != nil {
		return fmt.Errorf("group ddns missing (run scripts/install.sh first): %w", err)
	}
	gid, err := strconv.Atoi(grp.Gid)
	if err != nil {
		return fmt.Errorf("parse gid %q: %w", grp.Gid, err)
	}
	usr, err := user.Lookup("ddns")
	if err != nil {
		return fmt.Errorf("user ddns missing: %w", err)
	}
	uid, err := strconv.Atoi(usr.Uid)
	if err != nil {
		return fmt.Errorf("parse uid %q: %w", usr.Uid, err)
	}

	credPath := config.CredentialPath()
	if err := os.Lchown(credPath, 0, gid); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("chown credential: %w", err)
	}

	if err := os.Chmod(configPath, 0o640); err != nil {
		return fmt.Errorf("chmod config: %w", err)
	}
	if err := os.Lchown(configPath, 0, gid); err != nil {
		return fmt.Errorf("chown config: %w", err)
	}

	if err := os.Lchown(statePath, uid, gid); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("chown state: %w", err)
	}

	return nil
}
