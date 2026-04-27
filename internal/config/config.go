package config

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration wraps time.Duration so YAML can round-trip strings like "5m".
type Duration time.Duration

func (d Duration) D() time.Duration { return time.Duration(d) }

func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	var s string
	if err := node.Decode(&s); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) MarshalYAML() (any, error) {
	return time.Duration(d).String(), nil
}

type Config struct {
	Cloudflare CloudflareConfig `yaml:"cloudflare"`
	IP         IPConfig         `yaml:"ip"`
	Service    ServiceConfig    `yaml:"service"`
	Logging    LoggingConfig    `yaml:"logging"`
	State      StateConfig      `yaml:"state"`
}

type CloudflareConfig struct {
	Zone           string `yaml:"zone"`
	ZoneID         string `yaml:"zone_id"`
	Record         string `yaml:"record"`
	RecordIDv4     string `yaml:"record_id_v4"`
	RecordIDv6     string `yaml:"record_id_v6"`
	APITokenSecret string `yaml:"api_token_secret"`
	Proxied        bool   `yaml:"proxied"`
	TTL            int    `yaml:"ttl"`
}

type IPConfig struct {
	EnableIPv4  bool     `yaml:"enable_ipv4"`
	EnableIPv6  bool     `yaml:"enable_ipv6"`
	ProvidersV4 []string `yaml:"providers_v4"`
	ProvidersV6 []string `yaml:"providers_v6"`
}

type ServiceConfig struct {
	PollInterval      Duration `yaml:"poll_interval"`
	NetchangeDebounce Duration `yaml:"netchange_debounce"`
	HTTPTimeout       Duration `yaml:"http_timeout"`
	RetryAttempts     int      `yaml:"retry_attempts"`
	RetryBaseDelay    Duration `yaml:"retry_base_delay"`
}

type LoggingConfig struct {
	Path       string `yaml:"path"`
	MaxSizeMB  int    `yaml:"max_size_mb"`
	MaxBackups int    `yaml:"max_backups"`
	MaxAgeDays int    `yaml:"max_age_days"`
	Level      string `yaml:"level"`
}

type StateConfig struct {
	Path string `yaml:"path"`
}

// Defaults returns a config populated with sensible defaults.
func Defaults() Config {
	return Config{
		Cloudflare: CloudflareConfig{TTL: 300},
		IP: IPConfig{
			EnableIPv4: true,
			EnableIPv6: true,
			ProvidersV4: []string{
				"https://api.ipify.org",
				"https://ipv4.icanhazip.com",
				"https://1.1.1.1/cdn-cgi/trace",
			},
			ProvidersV6: []string{
				"https://api6.ipify.org",
				"https://ipv6.icanhazip.com",
			},
		},
		Service: ServiceConfig{
			PollInterval:      Duration(5 * time.Minute),
			NetchangeDebounce: Duration(15 * time.Second),
			HTTPTimeout:       Duration(10 * time.Second),
			RetryAttempts:     3,
			RetryBaseDelay:    Duration(2 * time.Second),
		},
		Logging: LoggingConfig{
			Path:       DefaultLogPath(),
			MaxSizeMB:  10,
			MaxBackups: 5,
			MaxAgeDays: 30,
			Level:      "info",
		},
		State: StateConfig{Path: DefaultStatePath()},
	}
}

// Load reads YAML from path, layered on top of Defaults().
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	c := Defaults()
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse yaml: %w", err)
	}
	return &c, nil
}

// Save writes config atomically (temp file + rename).
func Save(path string, c *Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("marshal yaml: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// Validate checks required fields for the run path.
func (c *Config) Validate() error {
	if c.Cloudflare.Zone == "" {
		return fmt.Errorf("cloudflare.zone is required")
	}
	if c.Cloudflare.ZoneID == "" {
		return fmt.Errorf("cloudflare.zone_id is empty (re-run `setup`)")
	}
	if c.Cloudflare.Record == "" {
		return fmt.Errorf("cloudflare.record is required")
	}
	if err := validateTokenPresence(c); err != nil {
		return err
	}
	if !c.IP.EnableIPv4 && !c.IP.EnableIPv6 {
		return fmt.Errorf("at least one of ip.enable_ipv4 / ip.enable_ipv6 must be true")
	}
	if c.IP.EnableIPv4 && len(c.IP.ProvidersV4) == 0 {
		return fmt.Errorf("ip.providers_v4 is empty but ipv4 is enabled")
	}
	if c.IP.EnableIPv6 && len(c.IP.ProvidersV6) == 0 {
		return fmt.Errorf("ip.providers_v6 is empty but ipv6 is enabled")
	}
	if c.IP.EnableIPv4 && c.Cloudflare.RecordIDv4 == "" {
		return fmt.Errorf("cloudflare.record_id_v4 is empty but ipv4 is enabled")
	}
	if c.IP.EnableIPv6 && c.Cloudflare.RecordIDv6 == "" {
		return fmt.Errorf("cloudflare.record_id_v6 is empty but ipv6 is enabled")
	}
	return nil
}
