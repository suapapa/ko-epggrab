package config

import (
	"bytes"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

const CurrentVersion = 1

// Paths holds infrastructure file paths and bind address from environment variables.
type Paths struct {
	HTTPAddr          string
	ConfigPath        string
	ChannelsCachePath string
	XMLTVPath         string
	XMLTVSockPath     string
}

// Config is the single YAML configuration persisted at CONFIG_PATH (config.yaml).
type Config struct {
	Version  int                          `yaml:"version" json:"version"`
	Schedule ScheduleConfig               `yaml:"schedule" json:"schedule"`
	Output   OutputConfig                 `yaml:"output" json:"output"`
	EPG      EPGConfig                    `yaml:"epg" json:"epg"`
	Channels map[string][]SelectedChannel `yaml:"channels" json:"channels"`
}

type ScheduleConfig struct {
	ChannelFetch  string `yaml:"channel_fetch" json:"channel_fetch"`
	XMLTVGenerate string `yaml:"xmltv_generate" json:"xmltv_generate"`
}

type OutputConfig struct {
	SendToSocket bool `yaml:"send_to_socket" json:"send_to_socket"`
}

type EPGConfig struct {
	FetchDays  int         `yaml:"fetch_days" json:"fetch_days"`
	Parallel   bool        `yaml:"parallel" json:"parallel"`
	HTTPProxy  string      `yaml:"http_proxy,omitempty" json:"http_proxy"`
	IDTemplate string      `yaml:"id_template" json:"id_template"`
	Title      TitleConfig `yaml:"title" json:"title"`
	XMLTV      XMLTVConfig `yaml:"xmltv" json:"xmltv"`
}

type TitleConfig struct {
	AddEpisodeNum  bool `yaml:"add_episode_num" json:"add_episode_num"`
	AddRebroadcast bool `yaml:"add_rebroadcast" json:"add_rebroadcast"`
}

type XMLTVConfig struct {
	AddDescription bool `yaml:"add_description" json:"add_description"`
	AddChannelIcon bool `yaml:"add_channel_icon" json:"add_channel_icon"`
	UseXMLTVNS     bool `yaml:"use_xmltv_ns" json:"use_xmltv_ns"`
}

type SelectedChannel struct {
	ServiceID string `yaml:"service_id" json:"service_id"`
	Name      string `yaml:"name,omitempty" json:"name,omitempty"`
	No        string `yaml:"no,omitempty" json:"no,omitempty"`
	Category  string `yaml:"category,omitempty" json:"category,omitempty"`
	IconURL   string `yaml:"icon_url,omitempty" json:"icon_url,omitempty"`
	ID        string `yaml:"id,omitempty" json:"id,omitempty"`
}

// DefaultPaths returns local development defaults.
func DefaultPaths() Paths {
	return Paths{
		HTTPAddr:          ":8080",
		ConfigPath:        "./conf/config.yaml",
		ChannelsCachePath: "./conf/channels.json",
		XMLTVPath:         "./epggrab/xmltv.xml",
		XMLTVSockPath:     "./epggrab/xmltv.sock",
	}
}

// LoadPathsFromEnv overrides default paths with environment variables.
func LoadPathsFromEnv() Paths {
	p := DefaultPaths()
	if v := os.Getenv("HTTP_ADDR"); v != "" {
		p.HTTPAddr = v
	}
	if v := os.Getenv("CONFIG_PATH"); v != "" {
		p.ConfigPath = v
	}
	if v := os.Getenv("CHANNELS_CACHE_PATH"); v != "" {
		p.ChannelsCachePath = v
	}
	if v := os.Getenv("XMLTV_PATH"); v != "" {
		p.XMLTVPath = v
	}
	if v := os.Getenv("XMLTV_SOCK_PATH"); v != "" {
		p.XMLTVSockPath = v
	}
	return p
}

// DefaultConfig returns a sensible initial Config, seeded with optional CRON_* env vars.
func DefaultConfig() Config {
	cronFetch := "0 0 * * 1"
	cronGen := "0 */12 * * *"
	if v := os.Getenv("CRON_CHANNEL_FETCH"); v != "" {
		cronFetch = v
	}
	if v := os.Getenv("CRON_GENERATE_XMLTV"); v != "" {
		cronGen = v
	}
	return Config{
		Version: CurrentVersion,
		Schedule: ScheduleConfig{
			ChannelFetch:  cronFetch,
			XMLTVGenerate: cronGen,
		},
		Output: OutputConfig{
			SendToSocket: true,
		},
		EPG: EPGConfig{
			FetchDays:  2,
			Parallel:   true,
			HTTPProxy:  "",
			IDTemplate: epg.DefaultIDTemplate,
			Title: TitleConfig{
				AddEpisodeNum:  true,
				AddRebroadcast: false,
			},
			XMLTV: XMLTVConfig{
				AddDescription: true,
				AddChannelIcon: true,
				UseXMLTVNS:     false,
			},
		},
		Channels: map[string][]SelectedChannel{},
	}
}

// ValidateCron checks a standard 5-field cron expression.
func ValidateCron(expr string) error {
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	_, err := parser.Parse(strings.TrimSpace(expr))
	return err
}

// NormalizeAndValidate fills missing defaults and validates all fields of Config.
func (c *Config) NormalizeAndValidate() error {
	if c.Version == 0 {
		c.Version = CurrentVersion
	}
	c.Schedule.ChannelFetch = strings.TrimSpace(c.Schedule.ChannelFetch)
	c.Schedule.XMLTVGenerate = strings.TrimSpace(c.Schedule.XMLTVGenerate)
	if err := ValidateCron(c.Schedule.ChannelFetch); err != nil {
		return fmt.Errorf("invalid schedule.channel_fetch: %w", err)
	}
	if err := ValidateCron(c.Schedule.XMLTVGenerate); err != nil {
		return fmt.Errorf("invalid schedule.xmltv_generate: %w", err)
	}

	if c.EPG.FetchDays <= 0 {
		c.EPG.FetchDays = 2
	}
	if c.EPG.FetchDays > 14 {
		return fmt.Errorf("epg.fetch_days must be between 1 and 14 (got %d)", c.EPG.FetchDays)
	}

	c.EPG.HTTPProxy = strings.TrimSpace(c.EPG.HTTPProxy)
	if c.EPG.HTTPProxy != "" {
		u, err := url.Parse(c.EPG.HTTPProxy)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return fmt.Errorf("invalid epg.http_proxy: %q", c.EPG.HTTPProxy)
		}
	}

	c.EPG.IDTemplate = strings.TrimSpace(c.EPG.IDTemplate)
	if c.EPG.IDTemplate == "" {
		c.EPG.IDTemplate = epg.DefaultIDTemplate
	}
	if err := epg.ValidateIDTemplate(c.EPG.IDTemplate); err != nil {
		return fmt.Errorf("invalid epg.id_template: %w", err)
	}

	normalized := make(map[string][]SelectedChannel)
	for prov, list := range c.Channels {
		provKey := strings.ToUpper(strings.TrimSpace(prov))
		if provKey == "" {
			continue
		}
		seen := make(map[string]bool, len(list))
		var cleaned []SelectedChannel
		for _, ch := range list {
			ch.ServiceID = strings.TrimSpace(ch.ServiceID)
			if ch.ServiceID == "" || seen[ch.ServiceID] {
				continue
			}
			seen[ch.ServiceID] = true
			ch.Name = strings.TrimSpace(ch.Name)
			ch.No = strings.TrimSpace(ch.No)
			ch.Category = strings.TrimSpace(ch.Category)
			ch.IconURL = strings.TrimSpace(ch.IconURL)
			ch.ID = strings.TrimSpace(ch.ID)
			cleaned = append(cleaned, ch)
		}
		if len(cleaned) > 0 {
			normalized[provKey] = cleaned
		}
	}
	c.Channels = normalized
	return nil
}

// CountSelected returns total selected channels and per-provider counts.
func (c Config) CountSelected() (total int, byProvider map[string]int) {
	byProvider = make(map[string]int, len(c.Channels))
	for p, chs := range c.Channels {
		if len(chs) == 0 {
			continue
		}
		byProvider[p] = len(chs)
		total += len(chs)
	}
	return total, byProvider
}

// ToFetchRequest converts Config into an epg.FetchRequest.
func (c Config) ToFetchRequest() epg.FetchRequest {
	sel := make(map[string][]epg.ChannelSelectionItem, len(c.Channels))
	for p, chs := range c.Channels {
		items := make([]epg.ChannelSelectionItem, len(chs))
		for i, ch := range chs {
			items[i] = epg.ChannelSelectionItem{
				ServiceID: ch.ServiceID,
				Name:      ch.Name,
				No:        ch.No,
				Category:  ch.Category,
				IconURL:   ch.IconURL,
				ID:        ch.ID,
			}
		}
		sel[p] = items
	}
	return epg.FetchRequest{
		FetchDays:      c.EPG.FetchDays,
		Parallel:       c.EPG.Parallel,
		HTTPProxy:      c.EPG.HTTPProxy,
		IDTemplate:     c.EPG.IDTemplate,
		AddChannelIcon: c.EPG.XMLTV.AddChannelIcon,
		Selected:       sel,
	}
}

// Manager guards runtime Config with an RWMutex and persists to config.yaml.
type Manager struct {
	mu    sync.RWMutex
	paths Paths
	cfg   Config
}

// NewManager loads config.yaml or initializes a default file if missing.
func NewManager(paths Paths) (*Manager, error) {
	m := &Manager{paths: paths}
	if err := m.loadOrInit(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) Paths() Paths {
	return m.paths
}

func (m *Manager) Get() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneConfig(m.cfg)
}

func (m *Manager) MarshalYAML() ([]byte, error) {
	m.mu.RLock()
	cfg := cloneConfig(m.cfg)
	m.mu.RUnlock()
	return marshalYAML(cfg)
}

func (m *Manager) Update(cfg Config) error {
	if err := cfg.NormalizeAndValidate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := writeYAMLAtomic(m.paths.ConfigPath, cfg); err != nil {
		return err
	}
	m.cfg = cloneConfig(cfg)
	return nil
}

func (m *Manager) loadOrInit() error {
	cfg := DefaultConfig()
	data, err := os.ReadFile(m.paths.ConfigPath)
	if err == nil {
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			return fmt.Errorf("parse %s: %w", m.paths.ConfigPath, err)
		}
		if err := cfg.NormalizeAndValidate(); err != nil {
			return fmt.Errorf("validate %s: %w", m.paths.ConfigPath, err)
		}
		m.cfg = cfg
		return nil
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", m.paths.ConfigPath, err)
	}

	if err := cfg.NormalizeAndValidate(); err != nil {
		return err
	}
	if err := writeYAMLAtomic(m.paths.ConfigPath, cfg); err != nil {
		return err
	}
	m.cfg = cfg
	return nil
}

func marshalYAML(cfg Config) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(cfg); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeYAMLAtomic(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := marshalYAML(cfg)
	if err != nil {
		return fmt.Errorf("marshal yaml: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename config: %w", err)
	}
	return nil
}

func cloneConfig(cfg Config) Config {
	out := cfg
	out.Channels = make(map[string][]SelectedChannel, len(cfg.Channels))
	for k, list := range cfg.Channels {
		cp := make([]SelectedChannel, len(list))
		copy(cp, list)
		out.Channels[k] = cp
	}
	return out
}
