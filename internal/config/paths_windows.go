//go:build windows

package config

import (
	"os"
	"path/filepath"
)

// DataDir returns %ProgramData%\ddns-service (or C:\ProgramData fallback).
func DataDir() string {
	pd := os.Getenv("ProgramData")
	if pd == "" {
		pd = `C:\ProgramData`
	}
	return filepath.Join(pd, "ddns-service")
}

// DefaultPath is the config.yaml location NSSM uses.
func DefaultPath() string { return filepath.Join(DataDir(), "config.yaml") }

// DefaultLogPath is the rotating log location.
func DefaultLogPath() string { return filepath.Join(DataDir(), "logs", "ddns.log") }

// DefaultStatePath is the last-seen-IPs state file.
func DefaultStatePath() string { return filepath.Join(DataDir(), "state.json") }
