package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/vazcooo1/ddns_script/internal/cloudflare"
	"github.com/vazcooo1/ddns_script/internal/config"
	"github.com/vazcooo1/ddns_script/internal/ipdisc"
	"github.com/vazcooo1/ddns_script/internal/netwatch"
	"github.com/vazcooo1/ddns_script/internal/state"
)

// Service bundles the decrypted token, Cloudflare client, and IP discoverer.
// Construct once via New, then call Run (service mode), CheckOnce (one-shot),
// or Test (dry-run).
type Service struct {
	cfg        *config.Config
	logger     *slog.Logger
	cf         *cloudflare.Client
	discoverer *ipdisc.Discoverer
}

func New(cfg *config.Config, logger *slog.Logger) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	token, err := loadToken(cfg)
	if err != nil {
		return nil, fmt.Errorf("decrypt token: %w", err)
	}
	return &Service{
		cfg:    cfg,
		logger: logger,
		cf: cloudflare.New(token, cloudflare.Options{
			Timeout:   cfg.Service.HTTPTimeout.D(),
			Retries:   cfg.Service.RetryAttempts,
			BaseDelay: cfg.Service.RetryBaseDelay.D(),
		}),
		discoverer: ipdisc.New(cfg.Service.HTTPTimeout.D()),
	}, nil
}

// Run is the main service loop invoked by the service manager (NSSM on
// Windows, systemd on Linux). Returns when ctx is cancelled.
func (s *Service) Run(ctx context.Context) error {
	s.logger.Info("ddns-service starting",
		"record", s.cfg.Cloudflare.Record,
		"zone", s.cfg.Cloudflare.Zone,
		"poll_interval", s.cfg.Service.PollInterval.D(),
		"netchange_debounce", s.cfg.Service.NetchangeDebounce.D(),
		"ipv4", s.cfg.IP.EnableIPv4,
		"ipv6", s.cfg.IP.EnableIPv6,
	)

	verifyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	tv, err := s.cf.VerifyToken(verifyCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("cloudflare token verify failed: %w", err)
	}
	if tv.Status != "active" {
		return fmt.Errorf("cloudflare token status = %q, expected active", tv.Status)
	}
	s.logger.Info("cloudflare token verified", "token_id", tv.ID)

	ticker := time.NewTicker(s.cfg.Service.PollInterval.D())
	defer ticker.Stop()

	netEvents, err := netwatch.Watch(ctx)
	if err != nil {
		s.logger.Warn("netwatch unavailable; running in poll-only mode", "err", err)
		netEvents = nil
	}

	debounceDur := s.cfg.Service.NetchangeDebounce.D()
	debounceTimer := time.NewTimer(debounceDur)
	debounceTimer.Stop()
	drainTimer(debounceTimer)

	// Startup check — don't wait a full poll interval before the first update.
	s.runCheck(ctx, "startup")

	for {
		select {
		case <-ctx.Done():
			s.logger.Info("shutdown signal received; exiting")
			return nil
		case <-ticker.C:
			s.runCheck(ctx, "tick")
		case _, ok := <-netEvents:
			if !ok {
				// netwatch channel closed (ctx cancelled from the watcher's side)
				netEvents = nil
				continue
			}
			s.logger.Debug("network change event; arming debounce", "wait", debounceDur)
			debounceTimer.Reset(debounceDur)
		case <-debounceTimer.C:
			s.runCheck(ctx, "netchange")
		}
	}
}

func (s *Service) runCheck(ctx context.Context, reason string) {
	if err := s.checkAndUpdate(ctx, reason); err != nil {
		s.logger.Error("check failed", "reason", reason, "err", err)
	}
}

// CheckOnce is used by the `check-now` subcommand.
func (s *Service) CheckOnce(ctx context.Context) error {
	return s.checkAndUpdate(ctx, "check-now")
}

// Test prints what the service would do without writing anything.
func (s *Service) Test(ctx context.Context) error {
	tv, err := s.cf.VerifyToken(ctx)
	if err != nil {
		return fmt.Errorf("token verify: %w", err)
	}
	s.logger.Info("token verified", "id", tv.ID, "status", tv.Status)

	if s.cfg.IP.EnableIPv4 {
		v4, err := s.discoverer.Discover(ctx, s.cfg.IP.ProvidersV4, ipdisc.FamilyV4)
		if err != nil {
			s.logger.Error("ipv4 discovery failed", "err", err)
		} else {
			s.logger.Info("current public IPv4", "ip", v4)
		}
		rs, err := s.cf.ListRecords(ctx, s.cfg.Cloudflare.ZoneID, s.cfg.Cloudflare.Record, "A")
		if err != nil {
			s.logger.Error("list A records failed", "err", err)
		} else {
			for _, r := range rs {
				s.logger.Info("cloudflare A record", "id", r.ID, "content", r.Content, "proxied", r.Proxied, "ttl", r.TTL)
			}
		}
	}
	if s.cfg.IP.EnableIPv6 {
		v6, err := s.discoverer.Discover(ctx, s.cfg.IP.ProvidersV6, ipdisc.FamilyV6)
		if err != nil {
			s.logger.Warn("ipv6 discovery failed (no v6 connectivity?)", "err", err)
		} else {
			s.logger.Info("current public IPv6", "ip", v6)
		}
		rs, err := s.cf.ListRecords(ctx, s.cfg.Cloudflare.ZoneID, s.cfg.Cloudflare.Record, "AAAA")
		if err != nil {
			s.logger.Warn("list AAAA records failed", "err", err)
		} else {
			for _, r := range rs {
				s.logger.Info("cloudflare AAAA record", "id", r.ID, "content", r.Content, "proxied", r.Proxied, "ttl", r.TTL)
			}
		}
	}
	return nil
}

// DeleteRecords deletes the A and/or AAAA records currently referenced in
// s.cfg (whichever have non-empty IDs), clears those IDs from cfg, and writes
// cfg back to disk via config.Save. Returns nil if no IDs are set.
//
// Atomicity: config.Save is called after each successful delete, so a failure
// on the second record leaves a recoverable on-disk state (the first id is
// already cleared). Idempotency: a 404 from Cloudflare (cloudflare.ErrNotFound)
// is treated as success — the record is gone, which is what the caller wants.
//
// Caller is responsible for any user confirmation; this method is non-interactive.
func (s *Service) DeleteRecords(ctx context.Context, configPath string) error {
	haveV4 := s.cfg.Cloudflare.RecordIDv4 != ""
	haveV6 := s.cfg.Cloudflare.RecordIDv6 != ""
	if !haveV4 && !haveV6 {
		return nil
	}
	if haveV4 {
		if err := s.deleteOne(ctx, configPath, "A", &s.cfg.Cloudflare.RecordIDv4); err != nil {
			return err
		}
	}
	if haveV6 {
		if err := s.deleteOne(ctx, configPath, "AAAA", &s.cfg.Cloudflare.RecordIDv6); err != nil {
			return err
		}
	}
	return nil
}

// deleteOne deletes a single record by id, treats 404 as already-gone,
// clears *idField, and persists the config before returning.
func (s *Service) deleteOne(ctx context.Context, configPath, recordType string, idField *string) error {
	id := *idField
	err := s.cf.DeleteRecord(ctx, s.cfg.Cloudflare.ZoneID, id)
	switch {
	case err == nil:
		s.logger.Info("record deleted", "type", recordType, "id", id)
	case errors.Is(err, cloudflare.ErrNotFound):
		s.logger.Info("record already gone", "type", recordType, "id", id)
	default:
		return fmt.Errorf("delete %s: %w", recordType, err)
	}
	*idField = ""
	if err := config.Save(configPath, s.cfg); err != nil {
		return fmt.Errorf("save config after %s delete: %w", recordType, err)
	}
	return nil
}

func (s *Service) checkAndUpdate(ctx context.Context, reason string) error {
	s.logger.Debug("check starting", "reason", reason)

	var curV4, curV6 string
	var errV4, errV6 error
	if s.cfg.IP.EnableIPv4 {
		curV4, errV4 = s.discoverer.Discover(ctx, s.cfg.IP.ProvidersV4, ipdisc.FamilyV4)
	}
	if s.cfg.IP.EnableIPv6 {
		curV6, errV6 = s.discoverer.Discover(ctx, s.cfg.IP.ProvidersV6, ipdisc.FamilyV6)
	}

	// v4 is expected to always work; v6 often won't on an IPv4-only ISP.
	if s.cfg.IP.EnableIPv4 && errV4 != nil {
		return fmt.Errorf("ipv4 discovery: %w", errV4)
	}
	if s.cfg.IP.EnableIPv6 && errV6 != nil {
		s.logger.Warn("ipv6 discovery failed; skipping AAAA update this round", "err", errV6)
	}

	st, err := state.Load(s.cfg.State.Path)
	if err != nil {
		return fmt.Errorf("load state: %w", err)
	}

	changed := false
	var updateErrs []error

	if s.cfg.IP.EnableIPv4 && curV4 != "" && curV4 != st.IPv4 {
		s.logger.Info("ipv4 changed", "from", st.IPv4, "to", curV4)
		if _, err := s.cf.UpdateRecord(ctx, s.cfg.Cloudflare.ZoneID, s.cfg.Cloudflare.RecordIDv4,
			cloudflare.UpdateRecordInput{Content: curV4}); err != nil {
			updateErrs = append(updateErrs, fmt.Errorf("update A: %w", err))
		} else {
			s.logger.Info("A record updated", "content", curV4)
			st.IPv4 = curV4
			changed = true
		}
	}
	if s.cfg.IP.EnableIPv6 && curV6 != "" && curV6 != st.IPv6 {
		s.logger.Info("ipv6 changed", "from", st.IPv6, "to", curV6)
		if _, err := s.cf.UpdateRecord(ctx, s.cfg.Cloudflare.ZoneID, s.cfg.Cloudflare.RecordIDv6,
			cloudflare.UpdateRecordInput{Content: curV6}); err != nil {
			updateErrs = append(updateErrs, fmt.Errorf("update AAAA: %w", err))
		} else {
			s.logger.Info("AAAA record updated", "content", curV6)
			st.IPv6 = curV6
			changed = true
		}
	}

	now := time.Now().UTC()
	st.LastOKAt = now
	if changed {
		st.UpdatedAt = now
	}
	if err := state.Save(s.cfg.State.Path, st); err != nil {
		return fmt.Errorf("save state: %w", err)
	}

	if len(updateErrs) > 0 {
		return errors.Join(updateErrs...)
	}
	if !changed {
		s.logger.Debug("no change", "reason", reason, "ipv4", curV4, "ipv6", curV6)
	}
	return nil
}

func drainTimer(t *time.Timer) {
	select {
	case <-t.C:
	default:
	}
}
