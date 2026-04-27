package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/vazcooo1/ddns_script/internal/config"
	"github.com/vazcooo1/ddns_script/internal/logging"
	"github.com/vazcooo1/ddns_script/internal/service"
	"github.com/vazcooo1/ddns_script/internal/setup"
)

var (
	buildVersion = "dev"
	buildCommit  = ""
	buildDate    = ""
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	rest := os.Args[2:]

	var err error
	switch cmd {
	case "setup":
		err = cmdSetup(rest)
	case "run":
		err = cmdRun(rest)
	case "check-now":
		err = cmdCheckNow(rest)
	case "test":
		err = cmdTest(rest)
	case "delete-records":
		err = cmdDeleteRecords(rest)
	case "version", "--version", "-v":
		fmt.Printf("ddns-service %s (commit %s, built %s)\n", buildVersion, buildCommit, buildDate)
	case "-h", "--help", "help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		printUsage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "Usage: ddns-service <command> [flags]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "Commands:")
	fmt.Fprintln(os.Stderr, "  setup           Interactive wizard — collect token, zone, record; encrypt and write config")
	fmt.Fprintln(os.Stderr, "  run             Service mode (invoked by the service manager: NSSM on Windows, systemd on Linux)")
	fmt.Fprintln(os.Stderr, "  check-now       One-shot: check current IP and update Cloudflare if changed, then exit")
	fmt.Fprintln(os.Stderr, "  test            Dry-run: verify token, print current IPs and what would change — no writes")
	fmt.Fprintln(os.Stderr, "  delete-records  Remove the A/AAAA records currently in config (useful before re-running setup at a different FQDN)")
	fmt.Fprintln(os.Stderr, "  version         Show version and build info")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "All subcommands accept -config <path> to override the config file location.")
	fmt.Fprintf(os.Stderr, "Default config path: %s\n", config.DefaultPath())
}

func addConfigFlag(fs *flag.FlagSet) *string {
	return fs.String("config", config.DefaultPath(), "path to config.yaml")
}

func cmdSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	cfgPath := addConfigFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx, cancel := signalContext()
	defer cancel()
	return setup.Run(ctx, *cfgPath)
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	cfgPath := addConfigFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	logger, closer, err := logging.Setup(cfg.Logging)
	if err != nil {
		return fmt.Errorf("logging setup: %w", err)
	}
	defer closer.Close()
	svc, err := service.New(cfg, logger)
	if err != nil {
		return err
	}
	ctx, cancel := signalContext()
	defer cancel()
	return svc.Run(ctx)
}

func cmdCheckNow(args []string) error {
	fs := flag.NewFlagSet("check-now", flag.ExitOnError)
	cfgPath := addConfigFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	svc, err := service.New(cfg, logger)
	if err != nil {
		return err
	}
	ctx, cancel := signalContext()
	defer cancel()
	return svc.CheckOnce(ctx)
}

func cmdTest(args []string) error {
	fs := flag.NewFlagSet("test", flag.ExitOnError)
	cfgPath := addConfigFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	svc, err := service.New(cfg, logger)
	if err != nil {
		return err
	}
	ctx, cancel := signalContext()
	defer cancel()
	return svc.Test(ctx)
}

func cmdDeleteRecords(args []string) error {
	fs := flag.NewFlagSet("delete-records", flag.ExitOnError)
	cfgPath := addConfigFlag(fs)
	force := fs.Bool("yes", false, "skip confirmation prompt")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}

	haveV4 := cfg.Cloudflare.RecordIDv4 != ""
	haveV6 := cfg.Cloudflare.RecordIDv6 != ""
	if !haveV4 && !haveV6 {
		fmt.Println("No record IDs in config — nothing to delete.")
		return nil
	}

	fmt.Printf("About to DELETE from Cloudflare zone %q:\n", cfg.Cloudflare.Zone)
	if haveV4 {
		fmt.Printf("  A    %s (id=%s)\n", cfg.Cloudflare.Record, cfg.Cloudflare.RecordIDv4)
	}
	if haveV6 {
		fmt.Printf("  AAAA %s (id=%s)\n", cfg.Cloudflare.Record, cfg.Cloudflare.RecordIDv6)
	}

	if !*force {
		in := bufio.NewReader(os.Stdin)
		fmt.Print("Proceed? [y/N]: ")
		line, _ := in.ReadString('\n')
		resp := strings.ToLower(strings.TrimSpace(line))
		if resp != "y" && resp != "yes" {
			return fmt.Errorf("aborted")
		}
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	svc, err := service.New(cfg, logger)
	if err != nil {
		return err
	}

	ctx, cancel := signalContext()
	defer cancel()

	if err := svc.DeleteRecords(ctx, *cfgPath); err != nil {
		return err
	}
	fmt.Println()
	fmt.Println("Record IDs cleared from config. Re-run `setup` to point at a different FQDN.")
	return nil
}

// signalContext wires Ctrl+C (SIGINT on POSIX, also NSSM's shutdown signal on
// Windows) and SIGTERM to context cancellation.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}
