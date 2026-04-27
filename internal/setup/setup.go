package setup

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/vazcooo1/ddns_script/internal/cloudflare"
	"github.com/vazcooo1/ddns_script/internal/config"
	"github.com/vazcooo1/ddns_script/internal/ipdisc"
	"github.com/vazcooo1/ddns_script/internal/state"
)

const banner = `ddns-service — Cloudflare Dynamic DNS`

// Run is the interactive wizard. It walks the user through collecting a
// Cloudflare token, choosing a zone/record, and then — crucially — discovers
// the current public IP before creating the record, because Cloudflare
// rejects placeholder IPs (0.0.0.0 / ::) on proxied records.
func Run(ctx context.Context, configPath string) error {
	fmt.Println(banner)
	fmt.Println()
	fmt.Println("This wizard will ask for your Cloudflare API token and zone/record details,")
	fmt.Println("then write an encrypted config file.")
	fmt.Println()
	fmt.Println("REQUIRED token permissions (scoped to the target zone only):")
	fmt.Println("  Zone → Zone → Read")
	fmt.Println("  Zone → DNS  → Edit")
	fmt.Println("Create one at: https://dash.cloudflare.com/profile/api-tokens")
	fmt.Println()

	in := bufio.NewReader(os.Stdin)
	cfg := config.Defaults()

	token, err := readPassword("Cloudflare API token: ")
	if err != nil {
		return err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return fmt.Errorf("token is empty")
	}

	cf := cloudflare.New(token, cloudflare.Options{Timeout: 15 * time.Second, Retries: 2})
	tv, err := cf.VerifyToken(ctx)
	if err != nil {
		return fmt.Errorf("token verify: %w", err)
	}
	if tv.Status != "active" {
		return fmt.Errorf("token status = %q (expected \"active\")", tv.Status)
	}
	fmt.Printf("  token verified (id=%s)\n\n", tv.ID)

	var zoneName, zoneID string
	for {
		zoneName, err = readLine(in, "Cloudflare zone (e.g. example.com): ", "")
		if err != nil {
			return err
		}
		zoneName = strings.TrimSpace(strings.ToLower(zoneName))
		if zoneName == "" {
			continue
		}
		zs, err := cf.ListZones(ctx, zoneName)
		if err != nil {
			return fmt.Errorf("list zones: %w", err)
		}
		if len(zs) == 0 {
			fmt.Printf("  no zone found matching %q — try again\n", zoneName)
			continue
		}
		zoneID = zs[0].ID
		fmt.Printf("  zone %s → id %s\n\n", zs[0].Name, zoneID)
		break
	}

	var recordName string
	fmt.Println()
	fmt.Println("Record FQDN — the hostname whose A/AAAA should track this machine's IP.")
	fmt.Printf("  Apex (root):  %s       ← pick this if www etc. should be CNAMEs to the root\n", zoneName)
	fmt.Printf("  Subdomain:    home.%s\n", zoneName)
	for {
		recordName, err = readLine(in, "FQDN: ", "")
		if err != nil {
			return err
		}
		recordName = strings.TrimSpace(strings.ToLower(recordName))
		if recordName == "" {
			continue
		}
		if !strings.HasSuffix(recordName, zoneName) {
			fmt.Printf("  record %q must be inside zone %q — try again\n", recordName, zoneName)
			continue
		}
		break
	}

	enableV4, err := readYesNo(in, "Manage IPv4 A record? [Y/n]: ", true)
	if err != nil {
		return err
	}
	enableV6, err := readYesNo(in, "Manage IPv6 AAAA record? [Y/n]: ", true)
	if err != nil {
		return err
	}
	if !enableV4 && !enableV6 {
		return fmt.Errorf("at least one of IPv4 or IPv6 must be enabled")
	}

	proxied, err := readYesNo(in, "Proxied through Cloudflare (orange cloud)? [y/N]: ", false)
	if err != nil {
		return err
	}

	// Cloudflare requires TTL=1 (automatic) on proxied records, so we skip
	// the prompt in that case instead of letting the user pick a value the
	// API will reject.
	var ttl int
	if proxied {
		ttl = 1
		fmt.Println("  (proxied → TTL automatic)")
	} else {
		ttlStr, err := readLine(in, "TTL in seconds [300]: ", "300")
		if err != nil {
			return err
		}
		ttl, err = strconv.Atoi(strings.TrimSpace(ttlStr))
		if err != nil || ttl < 60 {
			return fmt.Errorf("invalid TTL %q (must be a number ≥ 60)", ttlStr)
		}
	}

	pollStr, err := readLine(in, "Poll interval [5m]: ", "5m")
	if err != nil {
		return err
	}
	pollDur, err := time.ParseDuration(strings.TrimSpace(pollStr))
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", pollStr, err)
	}
	if pollDur < 30*time.Second {
		return fmt.Errorf("poll interval %s is too short (minimum 30s)", pollDur)
	}

	fmt.Println()

	disc := ipdisc.New(10 * time.Second)
	var curV4, curV6 string
	if enableV4 {
		fmt.Print("Discovering current public IPv4 ... ")
		v4, derr := disc.Discover(ctx, cfg.IP.ProvidersV4, ipdisc.FamilyV4)
		if derr != nil {
			fmt.Println("FAILED")
			return fmt.Errorf("ipv4 discovery: %w", derr)
		}
		curV4 = v4
		fmt.Println(curV4)
	}
	if enableV6 {
		fmt.Print("Discovering current public IPv6 ... ")
		v6, derr := disc.Discover(ctx, cfg.IP.ProvidersV6, ipdisc.FamilyV6)
		if derr != nil {
			fmt.Printf("FAILED (%v)\n", derr)
			skip, yerr := readYesNo(in, "Skip IPv6 AAAA management? [Y/n]: ", true)
			if yerr != nil {
				return yerr
			}
			if skip {
				enableV6 = false
			} else {
				return fmt.Errorf("IPv6 enabled but discovery failed: %w", derr)
			}
		} else {
			curV6 = v6
			fmt.Println(curV6)
		}
	}
	fmt.Println()

	var recordIDv4, recordIDv6 string
	var dnsIPv4, dnsIPv6 string
	if enableV4 {
		recordIDv4, dnsIPv4, err = resolveOrCreate(ctx, cf, zoneID, recordName, "A", curV4, ttl, proxied)
		if err != nil {
			return err
		}
	}
	if enableV6 {
		recordIDv6, dnsIPv6, err = resolveOrCreate(ctx, cf, zoneID, recordName, "AAAA", curV6, ttl, proxied)
		if err != nil {
			return err
		}
	}

	if err := storeToken(&cfg, token); err != nil {
		return fmt.Errorf("store token: %w", err)
	}

	cfg.Cloudflare.Zone = zoneName
	cfg.Cloudflare.ZoneID = zoneID
	cfg.Cloudflare.Record = recordName
	cfg.Cloudflare.RecordIDv4 = recordIDv4
	cfg.Cloudflare.RecordIDv6 = recordIDv6
	cfg.Cloudflare.Proxied = proxied
	cfg.Cloudflare.TTL = ttl
	cfg.IP.EnableIPv4 = enableV4
	cfg.IP.EnableIPv6 = enableV6
	cfg.Service.PollInterval = config.Duration(pollDur)

	if err := config.Save(configPath, &cfg); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	fmt.Printf("  config written: %s\n", configPath)

	// Prime state.json with the IPs we just wrote to DNS so the first service
	// tick sees no delta and skips a redundant PATCH.
	now := time.Now().UTC()
	st := &state.State{IPv4: dnsIPv4, IPv6: dnsIPv6, UpdatedAt: now, LastOKAt: now}
	if err := state.Save(cfg.State.Path, st); err != nil {
		fmt.Printf("  warn: could not prime state.json (%v); first tick will PATCH once\n", err)
	} else {
		fmt.Printf("  state primed:   %s\n", cfg.State.Path)
	}

	if err := fixSetupPermissions(configPath, cfg.State.Path); err != nil {
		return fmt.Errorf("fix file permissions: %w", err)
	}

	printPostInstall()
	return nil
}

// resolveOrCreate either finds an existing record (updating it if stale) or
// creates a new one, always with a real IP. Returns the record ID and the
// content now in DNS.
func resolveOrCreate(
	ctx context.Context,
	cf *cloudflare.Client,
	zoneID, recordName, recordType, desired string,
	ttl int, proxied bool,
) (recordID, nowInDNS string, err error) {
	rs, err := cf.ListRecords(ctx, zoneID, recordName, recordType)
	if err != nil {
		return "", "", fmt.Errorf("list %s records: %w", recordType, err)
	}
	if len(rs) > 0 {
		r := rs[0]
		if r.Content == desired {
			fmt.Printf("  %s %s already current at %s (id=%s)\n", recordType, r.Name, r.Content, r.ID)
			return r.ID, r.Content, nil
		}
		fmt.Printf("  existing %s %s is stale (%s → %s); updating\n", recordType, r.Name, r.Content, desired)
		if _, uerr := cf.UpdateRecord(ctx, zoneID, r.ID, cloudflare.UpdateRecordInput{Content: desired}); uerr != nil {
			return "", "", fmt.Errorf("update %s: %w", recordType, uerr)
		}
		return r.ID, desired, nil
	}
	fmt.Printf("  creating %s %s → %s (proxied=%v, ttl=%d)\n", recordType, recordName, desired, proxied, ttl)
	r, cerr := cf.CreateRecord(ctx, zoneID, cloudflare.CreateRecordInput{
		Type: recordType, Name: recordName, Content: desired, TTL: ttl, Proxied: proxied,
	})
	if cerr != nil {
		return "", "", fmt.Errorf("create %s: %w", recordType, cerr)
	}
	return r.ID, desired, nil
}

func readPassword(prompt string) (string, error) {
	fmt.Print(prompt)
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		var s string
		if _, err := fmt.Scanln(&s); err != nil {
			return "", err
		}
		return s, nil
	}
	b, err := term.ReadPassword(fd)
	fmt.Println()
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func readLine(in *bufio.Reader, prompt, defaultVal string) (string, error) {
	fmt.Print(prompt)
	line, err := in.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" && defaultVal != "" {
		return defaultVal, nil
	}
	return line, nil
}

func readYesNo(in *bufio.Reader, prompt string, defaultYes bool) (bool, error) {
	for {
		line, err := readLine(in, prompt, "")
		if err != nil {
			return false, err
		}
		line = strings.TrimSpace(strings.ToLower(line))
		if line == "" {
			return defaultYes, nil
		}
		switch line {
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		fmt.Println("  please answer y or n")
	}
}
