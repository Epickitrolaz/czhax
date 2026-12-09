package subghz

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// JamPresetStore holds persisted user-created 2.4 GHz jam presets alongside the
// read-only built-in presets in NRF24JamPresets.
type JamPresetStore struct {
	User []NRF24JamPreset `json:"presets"`
}

// DefaultJamPresetStorePath resolves the nRF24 preset store path next to the
// main CZHax config file (or ~/.config/czhax/nrf24_presets.json).
func DefaultJamPresetStorePath(configPath string) string {
	if strings.TrimSpace(configPath) != "" {
		return filepath.Join(filepath.Dir(configPath), "nrf24_presets.json")
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			base = "/tmp"
		} else {
			base = filepath.Join(home, ".config")
		}
	}
	return filepath.Join(base, "czhax", "nrf24_presets.json")
}

// LoadJamPresetStore reads user 2.4 GHz jam presets from disk. Missing files
// return an empty store with a nil error.
func LoadJamPresetStore(path string) (JamPresetStore, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultJamPresetStorePath("")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return JamPresetStore{}, nil
		}
		return JamPresetStore{}, err
	}
	var st JamPresetStore
	if err := json.Unmarshal(data, &st); err != nil {
		return JamPresetStore{}, err
	}
	cleaned := make([]NRF24JamPreset, 0, len(st.User))
	for _, p := range st.User {
		np, err := normalizeUserJamPreset(p)
		if err != nil {
			continue
		}
		cleaned = append(cleaned, np)
	}
	st.User = cleaned
	return st, nil
}

// SaveJamPresetStore writes user 2.4 GHz jam presets cleanly to disk.
func SaveJamPresetStore(path string, st JamPresetStore) error {
	if strings.TrimSpace(path) == "" {
		path = DefaultJamPresetStorePath("")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	cleaned := make([]NRF24JamPreset, 0, len(st.User))
	for _, p := range st.User {
		np, err := normalizeUserJamPreset(p)
		if err != nil {
			continue
		}
		cleaned = append(cleaned, np)
	}
	data, err := json.MarshalIndent(JamPresetStore{User: cleaned}, "", "  ")
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// BuiltInCount returns the number of read-only built-in presets.
func (s JamPresetStore) BuiltInCount() int {
	return len(NRF24JamPresets)
}

// All returns the combined list of built-in presets followed by user presets.
func (s JamPresetStore) All() []NRF24JamPreset {
	out := make([]NRF24JamPreset, 0, len(NRF24JamPresets)+len(s.User))
	for _, p := range NRF24JamPresets {
		cp := p
		cp.BuiltIn = true
		if len(p.List) > 0 {
			cp.List = append([]int(nil), p.List...)
		}
		out = append(out, cp)
	}
	for _, p := range s.User {
		cp := p
		cp.BuiltIn = false
		if len(p.List) > 0 {
			cp.List = append([]int(nil), p.List...)
		}
		out = append(out, cp)
	}
	return out
}

// ByIndex returns the preset at combined index i, clamped safely.
func (s JamPresetStore) ByIndex(i int) NRF24JamPreset {
	all := s.All()
	if len(all) == 0 {
		return NRF24JamPreset{}
	}
	if i < 0 {
		i = 0
	}
	if i >= len(all) {
		i = len(all) - 1
	}
	return all[i]
}

// IsBuiltInIndex reports whether combined index i refers to a built-in preset.
func (s JamPresetStore) IsBuiltInIndex(i int) bool {
	return i >= 0 && i < len(NRF24JamPresets)
}

// Create validates and appends a new user preset, returning its combined index.
func (s *JamPresetStore) Create(p NRF24JamPreset) (int, error) {
	np, err := normalizeUserJamPreset(p)
	if err != nil {
		return -1, err
	}
	if s.nameConflicts(np.Name, -1) {
		return -1, fmt.Errorf("preset %q already exists", np.Name)
	}
	s.User = append(s.User, np)
	return len(NRF24JamPresets) + len(s.User) - 1, nil
}

// Update replaces an existing user preset at combined index i.
func (s *JamPresetStore) Update(i int, p NRF24JamPreset) error {
	ui := i - len(NRF24JamPresets)
	if ui < 0 || ui >= len(s.User) {
		return fmt.Errorf("built-in presets are read-only")
	}
	if strings.TrimSpace(p.Name) == "" {
		p.Name = s.User[ui].Name
	}
	np, err := normalizeUserJamPreset(p)
	if err != nil {
		return err
	}
	if s.nameConflicts(np.Name, ui) {
		return fmt.Errorf("preset %q already exists", np.Name)
	}
	s.User[ui] = np
	return nil
}

// Rename changes the name of user preset at combined index i.
func (s *JamPresetStore) Rename(i int, newName string) error {
	ui := i - len(NRF24JamPresets)
	if ui < 0 || ui >= len(s.User) {
		return fmt.Errorf("built-in presets cannot be renamed")
	}
	trimmed := cleanPresetName(newName)
	if trimmed == "" {
		return fmt.Errorf("preset name required")
	}
	if s.nameConflicts(trimmed, ui) {
		return fmt.Errorf("preset %q already exists", trimmed)
	}
	s.User[ui].Name = trimmed
	return nil
}

// Delete removes user preset at combined index i and returns its name.
func (s *JamPresetStore) Delete(i int) (string, error) {
	ui := i - len(NRF24JamPresets)
	if ui < 0 || ui >= len(s.User) {
		return "", fmt.Errorf("built-in presets cannot be deleted")
	}
	name := s.User[ui].Name
	s.User = append(s.User[:ui], s.User[ui+1:]...)
	return name, nil
}

func (s JamPresetStore) nameConflicts(name string, skipUserIdx int) bool {
	for _, b := range NRF24JamPresets {
		if strings.EqualFold(b.Name, name) {
			return true
		}
	}
	for idx, u := range s.User {
		if idx == skipUserIdx {
			continue
		}
		if strings.EqualFold(u.Name, name) {
			return true
		}
	}
	return false
}

func cleanPresetName(raw string) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if len([]rune(s)) > 24 {
		runes := []rune(s)
		s = string(runes[:24])
	}
	return s
}

func normalizeUserJamPreset(p NRF24JamPreset) (NRF24JamPreset, error) {
	name := cleanPresetName(p.Name)
	if name == "" {
		return NRF24JamPreset{}, fmt.Errorf("preset name required")
	}
	p.Name = name
	p.BuiltIn = false
	p.HasOpts = true
	p.StartCh = clampNRFCh(p.StartCh)
	p.EndCh = clampNRFCh(p.EndCh)
	if p.EndCh < p.StartCh {
		p.StartCh, p.EndCh = p.EndCh, p.StartCh
	}
	p.SpotCh = clampNRFCh(p.SpotCh)
	if p.Mode < JamCarrier || p.Mode >= JamModeCount {
		p.Mode = JamSweep
	}
	if p.Step < 1 {
		p.Step = 1
	}
	if p.Step > 64 {
		p.Step = 64
	}
	if p.Order < JamOrderUp || p.Order >= JamOrderCount {
		p.Order = JamOrderUp
	}
	if p.CalCh < JamCalAuto {
		p.CalCh = JamCalAuto
	}
	if p.CalCh > 125 {
		p.CalCh = 125
	}
	if p.HopUS < 0 {
		p.HopUS = 0
	}
	if p.HopUS > 5_000_000 {
		p.HopUS = 5_000_000
	}
	if p.Rate < int(NRFRate1Mbps) || p.Rate > int(NRFRate250kbps) {
		p.Rate = int(NRFRate1Mbps)
	}
	if p.Power < int(NRFPowerMin) || p.Power > int(NRFPowerMax) {
		p.Power = int(NRFPowerMin)
	}
	if len(p.List) > 0 {
		listCopy := make([]int, len(p.List))
		for i, ch := range p.List {
			listCopy[i] = clampNRFCh(ch)
		}
		p.List = listCopy
	}
	return p, nil
}
