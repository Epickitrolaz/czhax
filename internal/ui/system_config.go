package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/config"
	"github.com/czhax/czhax/internal/subghz"
	"github.com/czhax/czhax/internal/theme"
	"github.com/czhax/czhax/internal/workdir"
)

type sysCfgField int

const (
	cfgFieldViewport sysCfgField = iota
	cfgFieldSidebar
	cfgFieldBorder
	cfgFieldNavMode
	cfgFieldKeyHints
	cfgFieldRefresh
	cfgFieldConfirmQuit
	cfgFieldWiFiColor
	cfgFieldSubGHzBand
	cfgFieldWorkDir
	cfgFieldReset
	cfgFieldCount
)

// SystemConfigView lets the user inspect and change every TUI configuration
// setting live and persist it to ~/.config/czhax/config.json.
type SystemConfigView struct {
	Cursor       int
	Editing      bool
	Input        string
	ConfirmReset bool
	SavedFlash   bool
	ASCII        bool
	Marquee      Marquee
}

func (v *SystemConfigView) Move(delta int) {
	v.Cursor = (v.Cursor + delta + int(cfgFieldCount)) % int(cfgFieldCount)
	v.ConfirmReset = false
	v.SavedFlash = false
}

func (v SystemConfigView) IsTextInput() bool {
	return v.Editing
}

func (v *SystemConfigView) HandleEsc() bool {
	if v.ConfirmReset {
		v.ConfirmReset = false
		return true
	}
	if v.Editing {
		v.Editing = false
		v.Input = ""
		return true
	}
	return false
}

func (v *SystemConfigView) BeginWorkDirEdit(cfg config.Config) {
	v.Input = cfg.WorkDir
	v.Editing = true
	v.SavedFlash = false
}

func (v *SystemConfigView) TextKey(msg tea.KeyMsg) {
	switch msg.Type {
	case tea.KeyBackspace, tea.KeyDelete:
		v.Input = dropLastRune(v.Input)
	case tea.KeyCtrlU:
		v.Input = ""
	case tea.KeySpace:
		v.Input += " "
	case tea.KeyRunes:
		v.Input += string(msg.Runes)
	}
}

func (v SystemConfigView) RenderLines(w, h int, pal theme.Palette, cfg config.Config, focused bool) []string {
	if v.ConfirmReset {
		return RenderConfirm(ConfirmOpts{
			Title:   "Reset Config",
			Warning: "Restore all TUI settings to defaults",
			Detail:  "Keeps IR profiles and saved captures",
			Verb:    "Reset",
			Focused: focused,
			ASCII:   v.ASCII,
		}, w, h, pal, v.Marquee)
	}
	if v.Editing {
		return RenderPrompt(PromptOpts{
			Title:    "Working Dir",
			Subtitle: "Path for captures, recordings, user files:",
			Value:    v.Input,
			Focused:  focused,
		}, w, h, pal, v.Marquee)
	}

	badge := RenderInfoBadge("SAVED", pal)
	if v.SavedFlash {
		badge = RenderBadge(BadgeOn, pal)
	}
	lines := []string{
		PaneHeaderMarquee("TUI Config", badge, w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	ok := styleSuccessBold(pal)
	mut := styleMuted(pal)
	txt := styleText(pal)
	warn := styleWarningBold(pal)
	accent := styleAccentPlain(pal)

	const labelW = 8
	cur := clampIndex(v.Cursor, int(cfgFieldCount))
	visH := h - 1
	start, end := ScrollWindow(int(cfgFieldCount), cur, visH)

	for i := start; i < end; i++ {
		f := sysCfgField(i)
		var lbl, val string
		valSty := txt

		switch f {
		case cfgFieldViewport:
			lbl = "Viewport"
			val = viewportLabel(cfg.Viewport)
			valSty = accent
		case cfgFieldSidebar:
			lbl = "Sidebar"
			val = sidebarLabel(cfg.Sidebar)
		case cfgFieldBorder:
			lbl = "Borders"
			val = borderLabel(cfg.Border)
		case cfgFieldNavMode:
			lbl = "NavKeys"
			val = navLabel(cfg.NavMode)
		case cfgFieldKeyHints:
			lbl = "KeyHints"
			if cfg.ShowKeyHints {
				val, valSty = "[ON]", ok
			} else {
				val, valSty = "[OFF]", mut
			}
		case cfgFieldRefresh:
			lbl = "Refresh"
			if cfg.RefreshSeconds <= 0 {
				val, valSty = "off", mut
			} else {
				val = fmt.Sprintf("%ds", cfg.RefreshSeconds)
			}
		case cfgFieldConfirmQuit:
			lbl = "AskQuit"
			if cfg.ConfirmQuit {
				val, valSty = "[ON]", ok
			} else {
				val, valSty = "[OFF]", mut
			}
		case cfgFieldWiFiColor:
			lbl = "WiFiClr"
			if cfg.WiFiColor == config.WiFiColorOneShot {
				val, valSty = "OneShot", warn
			} else {
				val, valSty = "Security", ok
			}
		case cfgFieldSubGHzBand:
			lbl = "SubBand"
			fe := subghz.SubGHzFrontendBySKU(cfg.SubGHzBand)
			val = fmt.Sprintf("%s (%s)", fe.SKU, fe.Name)
		case cfgFieldWorkDir:
			lbl = "WorkDir"
			val = workdir.Resolve(cfg.WorkDir)
			valSty = mut
		case cfgFieldReset:
			lbl = "Reset"
			val = "Restore defaults"
			valSty = warn
		}
		lines = append(lines, FormRow(lbl, val, labelW, i == cur, focused, v.ASCII, valSty, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func viewportLabel(m config.ViewportMode) string {
	switch m {
	case config.ViewportCZ5314:
		return "53x14"
	case config.ViewportCZ4510:
		return "45x10"
	case config.ViewportCZ4010:
		return "40x10"
	case config.ViewportWide:
		return "Wide"
	default:
		return "Auto"
	}
}

func sidebarLabel(m config.SidebarMode) string {
	switch m {
	case config.SidebarWide:
		return "Wide (8)"
	case config.SidebarSlim:
		return "Slim (5)"
	default:
		return "Auto"
	}
}

func borderLabel(m config.BorderMode) string {
	switch m {
	case config.BorderMinimal:
		return "Minimal"
	case config.BorderAscii:
		return "ASCII"
	default:
		return "Compact"
	}
}

func navLabel(m config.NavKeyMode) string {
	switch m {
	case config.NavWASD:
		return "Arrows+WASD"
	case config.NavArrows:
		return "Arrows"
	case config.NavFnSoft:
		return "Fn+FXZC"
	default:
		return "Arrows+hjkl"
	}
}

var viewportOrder = []config.ViewportMode{
	config.ViewportAuto,
	config.ViewportCZ5314,
	config.ViewportCZ4510,
	config.ViewportCZ4010,
	config.ViewportWide,
}

var sidebarOrder = []config.SidebarMode{
	config.SidebarAuto,
	config.SidebarWide,
	config.SidebarSlim,
}

var borderOrder = []config.BorderMode{
	config.BorderCompact,
	config.BorderMinimal,
	config.BorderAscii,
}

var navOrder = []config.NavKeyMode{
	config.NavArrowsVim,
	config.NavWASD,
	config.NavArrows,
	config.NavFnSoft,
}

var refreshOrder = []int{0, 1, 2, 5, 10, 30}

func cycleSlice[T comparable](items []T, cur T, delta int) T {
	idx := 0
	for i, item := range items {
		if item == cur {
			idx = i
			break
		}
	}
	next := (idx + delta + len(items)) % len(items)
	return items[next]
}

// adjustConfig updates the highlighted setting on m.Cfg, propagates live
// changes to active views, and persists config.json.
func (m *AppModel) adjustSystemConfig(delta int) tea.Cmd {
	v := &m.SystemConfig
	f := sysCfgField(clampIndex(v.Cursor, int(cfgFieldCount)))
	switch f {
	case cfgFieldViewport:
		m.Cfg.Viewport = cycleSlice(viewportOrder, m.Cfg.Viewport, delta)
	case cfgFieldSidebar:
		m.Cfg.Sidebar = cycleSlice(sidebarOrder, m.Cfg.Sidebar, delta)
	case cfgFieldBorder:
		m.Cfg.Border = cycleSlice(borderOrder, m.Cfg.Border, delta)
	case cfgFieldNavMode:
		m.Cfg.NavMode = cycleSlice(navOrder, m.Cfg.NavMode, delta)
	case cfgFieldKeyHints:
		m.Cfg.ShowKeyHints = !m.Cfg.ShowKeyHints
	case cfgFieldRefresh:
		m.Cfg.RefreshSeconds = cycleSlice(refreshOrder, m.Cfg.RefreshSeconds, delta)
	case cfgFieldConfirmQuit:
		m.Cfg.ConfirmQuit = !m.Cfg.ConfirmQuit
	case cfgFieldWiFiColor:
		if m.Cfg.WiFiColor == config.WiFiColorOneShot {
			m.Cfg.WiFiColor = config.WiFiColorSecurity
		} else {
			m.Cfg.WiFiColor = config.WiFiColorOneShot
		}
		m.WifiScan.ColorMode = m.Cfg.WiFiColor
		v.SavedFlash = true
		_ = config.Save(m.ConfigPath, m.Cfg)
		return tea.Batch(m.setStatus("Config saved"), m.maybeWPSScanCmd())
	case cfgFieldSubGHzBand:
		curIdx := m.SubGHz.frontendIndex()
		nextIdx := (curIdx + delta + len(subghz.SubGHzFrontends)) % len(subghz.SubGHzFrontends)
		fe := subghz.SubGHzFrontendByIndex(nextIdx)
		m.SubGHz.StopSpec()
		m.SubGHz.SetFrontend(fe)
		m.Cfg.SubGHzBand = fe.SKU
	case cfgFieldWorkDir, cfgFieldReset:
		return nil
	}
	v.SavedFlash = true
	if err := config.Save(m.ConfigPath, m.Cfg); err != nil {
		return m.setStatus("Save failed: " + err.Error())
	}
	if f == cfgFieldRefresh {
		return tea.Batch(m.setStatus("Config saved"), m.scheduleTick())
	}
	return m.setStatus("Config saved")
}

func (m AppModel) handleSystemConfigTextKey(k string, msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	v := &m.SystemConfig
	switch k {
	case "esc":
		v.HandleEsc()
		return m, nil
	case "enter":
		dir := strings.TrimSpace(v.Input)
		if dir == "" {
			dir = workdir.Default()
		}
		resolved := workdir.Resolve(dir)
		_ = workdir.Ensure(resolved)
		m.Cfg.WorkDir = resolved
		m.WorkDir = resolved
		m.Files.Root = resolved
		m.Files.Rel = ""
		m.Files.Reload()
		m.BluetoothScan.WorkDir = resolved
		m.BluetoothEmu.WorkDir = resolved
		m.WifiEvil.BaseDir = resolved
		m.WifiEvil.CaptureDir = workdir.Captures(resolved)
		m.WifiCrack.WorkDir = resolved
		m.WifiCrack.CaptureDir = workdir.Captures(resolved)
		m.WifiCrack.WordlistDir = workdir.Wordlists(resolved)
		m.WifiCrack.Reload()
		m.SubGHz.Dir = workdir.SubGHz(resolved)
		m.SubGHz.RefreshFiles()
		m.G24GHz.LogDir = workdir.Captures(resolved)
		v.Editing = false
		v.Input = ""
		v.SavedFlash = true
		if err := config.Save(m.ConfigPath, m.Cfg); err != nil {
			return m, m.setStatus("Save failed: " + err.Error())
		}
		return m, m.setStatus("WorkDir: " + resolved)
	default:
		v.TextKey(msg)
		return m, nil
	}
}
