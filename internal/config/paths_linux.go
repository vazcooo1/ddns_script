//go:build linux

package config

import "path/filepath"

const (
	sysConfigDir = "/etc/ddns-service"
	dataDir      = "/var/lib/ddns-service"
	logDir       = "/var/log/ddns-service"
)

// DataDir is the writable runtime data directory (state).
func DataDir() string { return dataDir }

// DefaultPath is /etc/ddns-service/config.yaml.
func DefaultPath() string { return filepath.Join(sysConfigDir, "config.yaml") }

// CredentialPath is the encrypted systemd-creds blob for the Cloudflare token.
func CredentialPath() string { return filepath.Join(sysConfigDir, "credentials/cf_token.cred") }

// DefaultLogPath is the rotating log location.
func DefaultLogPath() string { return filepath.Join(logDir, "ddns.log") }

// DefaultStatePath is the last-seen-IPs state file.
func DefaultStatePath() string { return filepath.Join(dataDir, "state.json") }
