//go:build windows

package service

import (
	"github.com/vazcooo1/ddns_script/internal/config"
	"github.com/vazcooo1/ddns_script/internal/secret"
)

func loadToken(cfg *config.Config) (string, error) {
	return secret.UnprotectBase64(cfg.Cloudflare.APITokenSecret)
}
