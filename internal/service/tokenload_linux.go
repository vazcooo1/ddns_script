//go:build linux

package service

import (
	"github.com/vazcooo1/ddns_script/internal/config"
	"github.com/vazcooo1/ddns_script/internal/secret"
)

func loadToken(_ *config.Config) (string, error) {
	return secret.LoadToken(config.CredentialPath())
}
