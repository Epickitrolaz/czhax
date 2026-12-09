package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/czhax/czhax/internal/workdir"
)

type ViewportMode string

const (
	ViewportAuto   ViewportMode = "auto"
	ViewportCZ5314 ViewportMode = "cz53x14"
	ViewportCZ4510 ViewportMode = "cz45x10"
	ViewportCZ4010 ViewportMode = "cz40x10"
	ViewportWide   ViewportMode = "wide"
)

type SidebarMode string

const (
	SidebarAuto SidebarMode = "auto"
	SidebarWide SidebarMode = "wide"
	SidebarSlim SidebarMode = "slim"
)

type BorderMode string

const (
	BorderCompact BorderMode = "compact"
	BorderMinimal BorderMode = "minimal"
	BorderAscii   BorderMode = "ascii"
)

type NavKeyMode string

const (
	NavArrowsVim NavKeyMode = "arrows_vim"
	NavWASD      NavKeyMode = "wasd"
	NavArrows    NavKeyMode = "arrows"
	NavFnSoft    NavKeyMode = "fn_soft"
)

type Config struct {
	Theme          string       `json:"theme"`
	Viewport       ViewportMode `json:"viewport"`
	Sidebar        SidebarMode  `json:"sidebar"`
	Border         BorderMode   `json:"border"`
	ShowKeyHints   bool         `json:"show_key_hints"`
	NavMode        NavKeyMode   `json:"nav_mode"`
	RefreshSeconds int          `json:"refresh_seconds"`
	ConfirmQuit    bool         `json:"confirm_quit"`
	IRFlipperDir   string       `json:"ir_flipper_dir,omitempty"`
	IRMiDir        string       `json:"ir_mi_dir,omitempty"`
	OneShotDir     string       `json:"oneshot_dir,omitempty"`
	WorkDir        string       `json:"work_dir,omitempty"`
	WiFiColor      string       `json:"wifi_color_mode,omitempty"` // security|oneshot
	SubGHzBand     string       `json:"subghz_band,omitempty"`     // 424|824|924 (default 424)
}

const (
	WiFiColorSecurity = "security"
	WiFiColorOneShot  = "oneshot"
)

func Default() Config {
	return Config{
		Theme:          "mono-hi",
		Viewport:       ViewportAuto,
		Sidebar:        SidebarAuto,
		Border:         BorderCompact,
		ShowKeyHints:   true,
		NavMode:        NavArrowsVim,
		RefreshSeconds: 2,
		ConfirmQuit:    true,
		WiFiColor:      WiFiColorSecurity,
		SubGHzBand:     "424",
		WorkDir:        workdir.Default(),
	}
}

func DefaultPath() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			base = "/tmp"
		} else {
			base = filepath.Join(home, ".config")
		}
	}
	return filepath.Join(base, "czhax", "config.json")
}

func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		path = DefaultPath()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default(), err
	}
	cfg.normalize()
	return cfg, nil
}

func Save(path string, cfg Config) error {
	if path == "" {
		path = DefaultPath()
	}
	cfg.normalize()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func (c *Config) normalize() {
	c.Theme = "mono-hi"
	if strings.TrimSpace(c.WorkDir) == "" {
		c.WorkDir = workdir.Default()
	} else {
		c.WorkDir = workdir.Resolve(c.WorkDir)
	}
	switch c.SubGHzBand {
	case "424", "824", "924":
	default:
		c.SubGHzBand = "424"
	}
	switch c.Viewport {
	case ViewportAuto, ViewportCZ5314, ViewportCZ4510, ViewportCZ4010, ViewportWide:
	default:
		c.Viewport = ViewportAuto
	}
	switch c.Sidebar {
	case SidebarAuto, SidebarWide, SidebarSlim:
	default:
		c.Sidebar = SidebarAuto
	}
	switch c.Border {
	case BorderCompact, BorderMinimal, BorderAscii:
	default:
		c.Border = BorderCompact
	}
	switch c.NavMode {
	case NavArrowsVim, NavWASD, NavArrows, NavFnSoft:
	default:
		c.NavMode = NavArrowsVim
	}
	if c.RefreshSeconds < 0 {
		c.RefreshSeconds = 0
	}
	if c.RefreshSeconds > 60 {
		c.RefreshSeconds = 60
	}
	switch c.WiFiColor {
	case WiFiColorSecurity, WiFiColorOneShot:
	default:
		c.WiFiColor = WiFiColorSecurity
	}
}
