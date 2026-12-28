package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagerInitUpdateReload(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{
		HTTPAddr:          ":8080",
		ConfigPath:        filepath.Join(dir, "config.yaml"),
		ChannelsCachePath: filepath.Join(dir, "channels.json"),
		XMLTVPath:         filepath.Join(dir, "xmltv.xml"),
		XMLTVSockPath:     filepath.Join(dir, "xmltv.sock"),
	}

	mgr, err := NewManager(paths)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	cfg := mgr.Get()
	if cfg.Version != CurrentVersion {
		t.Fatalf("version = %d, want %d", cfg.Version, CurrentVersion)
	}
	if cfg.EPG.FetchDays != 2 || !cfg.EPG.Parallel {
		t.Fatalf("unexpected defaults: %+v", cfg.EPG)
	}

	cfg.Schedule.XMLTVGenerate = "0 */6 * * *"
	cfg.EPG.FetchDays = 3
	cfg.Channels = map[string][]SelectedChannel{
		"naver": {
			{ServiceID: "814574", Name: "KBS1"},
			{ServiceID: "814574", Name: "KBS1 dup"},
			{ServiceID: "814575", Name: "KBS2"},
		},
	}
	if err := mgr.Update(cfg); err != nil {
		t.Fatalf("Update: %v", err)
	}

	raw, err := os.ReadFile(paths.ConfigPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(raw), "NAVER:") || !strings.Contains(string(raw), `service_id: "814574"`) {
		t.Fatalf("unexpected yaml content:\n%s", string(raw))
	}

	// Reload from disk.
	mgr2, err := NewManager(paths)
	if err != nil {
		t.Fatalf("reload NewManager: %v", err)
	}
	got := mgr2.Get()
	if len(got.Channels["NAVER"]) != 2 {
		t.Fatalf("expected 2 deduplicated NAVER channels, got %d", len(got.Channels["NAVER"]))
	}
	if got.Schedule.XMLTVGenerate != "0 */6 * * *" {
		t.Fatalf("schedule mismatch: %s", got.Schedule.XMLTVGenerate)
	}
}

func TestConfigValidationErrors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"bad cron", func(c *Config) { c.Schedule.ChannelFetch = "not a cron" }},
		{"bad days", func(c *Config) { c.EPG.FetchDays = 99 }},
		{"bad proxy", func(c *Config) { c.EPG.HTTPProxy = "not-a-url" }},
		{"bad template", func(c *Config) { c.EPG.IDTemplate = "{{.UnknownField}}" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			tc.mutate(&cfg)
			if err := cfg.NormalizeAndValidate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}
