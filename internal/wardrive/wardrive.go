// Package wardrive runs multi-adapter WiFi wardriving: every selected
// interface scans its own slice of the channel plan in parallel while the GNSS
// fix is stamped onto every observation and exported as WiGLE CSV, GPX, KML and
// JSONL.
package wardrive

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/czhax/czhax/internal/gps"
	"github.com/czhax/czhax/internal/wifi"
)

// Formats selects the export files a session produces.
type Formats struct {
	CSV   bool
	GPX   bool
	KML   bool
	JSONL bool
}

// Any reports whether at least one format is enabled.
func (f Formats) Any() bool { return f.CSV || f.GPX || f.KML || f.JSONL }

// Label renders the enabled formats in a compact form for the UI.
func (f Formats) Label() string {
	var out []string
	if f.CSV {
		out = append(out, "CSV")
	}
	if f.GPX {
		out = append(out, "GPX")
	}
	if f.KML {
		out = append(out, "KML")
	}
	if f.JSONL {
		out = append(out, "JSONL")
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, "+")
}

// Config describes one wardriving session.
type Config struct {
	Ifaces    []string
	Channels  []int
	Dwell     time.Duration
	OutBase   string // path without extension
	Formats   Formats
	GPSDevice string
	GPSBaud   int
}

// Observation is one access point aggregated across all adapters.
type Observation struct {
	BSSID     string    `json:"bssid"`
	SSID      string    `json:"ssid"`
	Security  string    `json:"security"`
	Channel   int       `json:"channel"`
	FreqMHz   int       `json:"freq_mhz"`
	RSSI      int       `json:"rssi"`
	Iface     string    `json:"iface"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	AltM      float64   `json:"alt_m"`
	HasPos    bool      `json:"has_pos"`
	Sightings int       `json:"sightings"`
}

// IfaceStat is the live counter block for one adapter.
type IfaceStat struct {
	Name     string
	Freq     int
	Scans    int
	Errors   int
	LastErr  string
	LastScan time.Time
}

// Status is a consistent snapshot for the UI.
type Status struct {
	Running   bool
	Started   time.Time
	Elapsed   time.Duration
	APs       int
	Sightings int
	Scans     int
	Errors    int
	Ifaces    []IfaceStat
	Fix       gps.Fix
	GPSDevice string
	GPSErr    string
	Files     []string
	OutBase   string
	Log       []string
}

// Result is returned when a session finishes.
type Result struct {
	APs       int
	Sightings int
	Scans     int
	Errors    int
	Duration  time.Duration
	Files     []string
	OutBase   string
}

// Runner owns one session. All exported methods are goroutine safe.
type Runner struct {
	cfg Config

	scanFn    func(iface string, freqMHz int) ([]wifi.Network, error)
	prepareFn func(iface string) error
	releaseFn func(iface string) error
	gpsOpenFn func(device string, baud int) (*gps.Reader, error)

	mu       sync.Mutex
	status   Status
	obs      map[string]*Observation
	order    []string
	log      []string
	writers  *writers
	gpsr     *gps.Reader
	started  time.Time
	finished bool
}

// New creates a runner with the production dependencies.
func New(cfg Config) *Runner {
	r := &Runner{
		cfg:    cfg,
		obs:    map[string]*Observation{},
		status: Status{OutBase: cfg.OutBase, GPSDevice: cfg.GPSDevice},
	}
	r.scanFn = wifi.ScanNetworksFreq
	r.prepareFn = wifi.PrepareScanIface
	r.releaseFn = wifi.ReleaseScanIface
	r.gpsOpenFn = gps.Open
	return r
}

// SetScanFunc overrides the scanner (tests).
func (r *Runner) SetScanFunc(fn func(iface string, freqMHz int) ([]wifi.Network, error)) {
	if fn != nil {
		r.scanFn = fn
	}
}

// SetIfaceHooks overrides interface prepare/release (tests).
func (r *Runner) SetIfaceHooks(prepare, release func(iface string) error) {
	if prepare != nil {
		r.prepareFn = prepare
	}
	if release != nil {
		r.releaseFn = release
	}
}

// SetGPSOpener overrides the GNSS opener (tests).
func (r *Runner) SetGPSOpener(fn func(device string, baud int) (*gps.Reader, error)) {
	if fn != nil {
		r.gpsOpenFn = fn
	}
}

// Status returns the live snapshot.
func (r *Runner) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.status
	st.Elapsed = 0
	if r.status.Running && !r.started.IsZero() {
		st.Elapsed = time.Since(r.started)
	}
	st.APs = len(r.order)
	st.Ifaces = append([]IfaceStat(nil), r.status.Ifaces...)
	st.Files = append([]string(nil), r.status.Files...)
	st.Log = append([]string(nil), r.log...)
	if r.gpsr != nil {
		snap := r.gpsr.Snapshot()
		st.Fix = snap.Fix
		if snap.Err != "" {
			st.GPSErr = snap.Err
		}
	}
	return st
}

func (r *Runner) addLog(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	r.log = append(r.log, line)
	if len(r.log) > 120 {
		r.log = r.log[len(r.log)-120:]
	}
}

// Logf appends a UI-visible line.
func (r *Runner) Logf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.addLog(format, args...)
}

// Run executes the session until ctx is cancelled.
func (r *Runner) Run(ctx context.Context) Result {
	started := time.Now()
	cfg := r.cfg
	if len(cfg.Channels) == 0 {
		cfg.Channels = PlanByIndex(0)
	}
	if cfg.Dwell <= 0 {
		cfg.Dwell = time.Second
	}

	ifaces := append([]string(nil), cfg.Ifaces...)
	if len(ifaces) == 0 {
		names := wifi.WirelessNames()
		ifaces = names
	}
	if len(ifaces) == 0 {
		r.mu.Lock()
		r.addLog("no wireless interface available")
		r.mu.Unlock()
		return Result{Duration: time.Since(started)}
	}

	// GNSS is optional: a failing receiver must not stop the survey.
	if strings.TrimSpace(cfg.GPSDevice) != "" {
		reader, err := r.gpsOpenFn(cfg.GPSDevice, cfg.GPSBaud)
		if err != nil {
			r.mu.Lock()
			r.status.GPSErr = err.Error()
			r.addLog("gps: %v", err)
			r.mu.Unlock()
		} else {
			r.mu.Lock()
			r.gpsr = reader
			r.mu.Unlock()
		}
	}

	r.mu.Lock()
	r.started = started
	r.status.Running = true
	r.status.Started = started
	r.status.Ifaces = make([]IfaceStat, 0, len(ifaces))
	for _, name := range ifaces {
		r.status.Ifaces = append(r.status.Ifaces, IfaceStat{Name: name})
	}
	if cfg.Formats.Any() {
		w, files, err := newWriters(cfg.OutBase, cfg.Formats)
		if err != nil {
			r.addLog("output: %v", err)
		} else {
			r.writers = w
			r.status.Files = files
		}
	}
	r.addLog("survey start · %d iface(s) · %d channels", len(ifaces), len(cfg.Channels))
	r.mu.Unlock()

	var wg sync.WaitGroup
	for _, name := range ifaces {
		name := name
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.worker(ctx, name, cfg.Channels, cfg.Dwell)
		}()
	}
	wg.Wait()

	r.mu.Lock()
	r.status.Running = false
	r.finished = true
	duration := time.Since(started)
	res := Result{
		APs:       len(r.order),
		Sightings: r.status.Sightings,
		Scans:     r.status.Scans,
		Errors:    r.status.Errors,
		Duration:  duration,
		Files:     append([]string(nil), r.status.Files...),
		OutBase:   cfg.OutBase,
	}
	obs := r.snapshotObsLocked()
	w := r.writers
	reader := r.gpsr
	r.gpsr = nil
	r.addLog("survey stop · %d APs · %d sightings", res.APs, res.Sightings)
	r.mu.Unlock()

	if w != nil {
		if err := w.writeMaps(obs); err != nil {
			r.Logf("output: %v", err)
		}
		res.Files = w.Files()
		r.mu.Lock()
		r.status.Files = append([]string(nil), res.Files...)
		r.mu.Unlock()
		_ = w.Close()
	}
	if reader != nil {
		_ = reader.Close()
	}
	return res
}

func (r *Runner) worker(ctx context.Context, iface string, channels []int, dwell time.Duration) {
	r.mu.Lock()
	r.status.Ifaces = r.ensureStatLocked(iface)
	r.mu.Unlock()

	if r.prepareFn != nil {
		if err := r.prepareFn(iface); err != nil {
			r.setIfaceErr(iface, err)
		}
	}
	defer func() {
		if r.releaseFn != nil {
			_ = r.releaseFn(iface)
		}
	}()

	for {
		for _, freq := range channels {
			if ctx.Err() != nil {
				return
			}
			start := time.Now()
			nets, err := r.scanFn(iface, freq)
			if err != nil {
				r.setIfaceErr(iface, err)
			} else {
				r.ingest(iface, freq, nets)
			}
			r.mu.Lock()
			r.status.Scans++
			for i := range r.status.Ifaces {
				if r.status.Ifaces[i].Name == iface {
					r.status.Ifaces[i].Freq = freq
					r.status.Ifaces[i].LastScan = start
					if err == nil {
						r.status.Ifaces[i].Scans++
					} else {
						r.status.Ifaces[i].Errors++
					}
				}
			}
			r.mu.Unlock()
			remaining := dwell - time.Since(start)
			if remaining > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(remaining):
				}
			}
		}
	}
}

func (r *Runner) ensureStatLocked(iface string) []IfaceStat {
	for i := range r.status.Ifaces {
		if r.status.Ifaces[i].Name == iface {
			return r.status.Ifaces
		}
	}
	return append(r.status.Ifaces, IfaceStat{Name: iface})
}

func (r *Runner) setIfaceErr(iface string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status.Errors++
	for i := range r.status.Ifaces {
		if r.status.Ifaces[i].Name == iface {
			r.status.Ifaces[i].LastErr = err.Error()
		}
	}
	if err != nil {
		r.addLog("%s: %s", iface, shortErr(err))
	}
}

func shortErr(err error) string {
	msg := strings.TrimSpace(err.Error())
	if len(msg) > 60 {
		msg = msg[:60]
	}
	return msg
}

// ingest merges one scan result into the session store and exports new data.
func (r *Runner) ingest(iface string, freq int, nets []wifi.Network) {
	now := time.Now()
	r.mu.Lock()
	var fix gps.Fix
	if r.gpsr != nil {
		fix = r.gpsr.Snapshot().Fix
	}
	var fresh []Observation
	for _, n := range nets {
		bssid := strings.ToUpper(strings.TrimSpace(n.BSSID))
		if bssid == "" {
			continue
		}
		r.status.Sightings++
		freqMHz := freq
		if n.Freq != "" {
			if f, err := strconv.ParseFloat(strings.Fields(n.Freq)[0], 64); err == nil && f > 0 {
				freqMHz = int(f)
			}
		}
		obs, ok := r.obs[bssid]
		if !ok {
			obs = &Observation{
				BSSID:     bssid,
				SSID:      strings.TrimSpace(n.SSID),
				Security:  n.Security,
				Channel:   wifi.ChannelNumber(n),
				FreqMHz:   freqMHz,
				RSSI:      n.RSSI,
				Iface:     iface,
				FirstSeen: now,
				LastSeen:  now,
				Sightings: 1,
			}
			r.applyPositionLocked(obs, fix, now)
			r.obs[bssid] = obs
			r.order = append(r.order, bssid)
			fresh = append(fresh, *obs)
			continue
		}
		obs.LastSeen = now
		obs.Sightings++
		if n.RSSI < obs.RSSI || obs.RSSI == 0 {
			obs.RSSI = n.RSSI
			obs.Iface = iface
			obs.FreqMHz = freqMHz
			obs.Channel = wifi.ChannelNumber(n)
			r.applyPositionLocked(obs, fix, now)
			fresh = append(fresh, *obs)
		}
		if obs.SSID == "" && n.SSID != "" {
			obs.SSID = strings.TrimSpace(n.SSID)
		}
		if obs.Security == "" && n.Security != "" {
			obs.Security = n.Security
		}
	}
	w := r.writers
	r.mu.Unlock()

	if w != nil {
		for _, o := range fresh {
			w.row(o)
		}
		r.mu.Lock()
		r.status.Files = w.Files()
		r.mu.Unlock()
	}
	if len(fresh) > 0 && w != nil {
		r.mu.Lock()
		newAPs := len(r.order)
		r.mu.Unlock()
		if newAPs%10 == 0 {
			_ = w.writeMaps(r.SnapshotObs())
			r.mu.Lock()
			r.status.Files = w.Files()
			r.mu.Unlock()
		}
	}
}

func (r *Runner) applyPositionLocked(obs *Observation, fix gps.Fix, now time.Time) {
	if !fix.HasPos || fix.Quality == 0 {
		return
	}
	obs.Lat = fix.Lat
	obs.Lon = fix.Lon
	obs.AltM = fix.AltM
	obs.HasPos = true
}

func (r *Runner) snapshotObsLocked() []Observation {
	out := make([]Observation, 0, len(r.order))
	for _, key := range r.order {
		if o, ok := r.obs[key]; ok {
			out = append(out, *o)
		}
	}
	return out
}

// SnapshotObs returns a copy of all observations sorted by BSSID.
func (r *Runner) SnapshotObs() []Observation {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.snapshotObsLocked()
	sort.Slice(out, func(i, j int) bool { return out[i].BSSID < out[j].BSSID })
	return out
}

// BandPlan is one selectable channel plan.
type BandPlan struct {
	Key      string
	Label    string
	Channels []int
}

// BandPlans are the selectable channel presets.
var BandPlans = []BandPlan{
	{Key: "2.4", Label: "2.4 GHz 1-13", Channels: freqRange(2412, 2472, 5)},
	{Key: "5", Label: "5 GHz UNII", Channels: fiveGHz()},
	{Key: "both", Label: "2.4 + 5 GHz", Channels: append(freqRange(2412, 2472, 5), fiveGHz()...)},
}

// PlanByIndex returns the channels for a band preset.
func PlanByIndex(i int) []int {
	if i < 0 || i >= len(BandPlans) {
		i = 0
	}
	return append([]int(nil), BandPlans[i].Channels...)
}

// BandLabel returns the human label for a preset index.
func BandLabel(i int) string {
	if i < 0 || i >= len(BandPlans) {
		return BandPlans[0].Label
	}
	return BandPlans[i].Label
}

// DwellPresets are the selectable per-channel dwell times.
var DwellPresets = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 3 * time.Second}

// DwellLabel renders a dwell time.
func DwellLabel(d time.Duration) string {
	return fmt.Sprintf("%d ms", d.Milliseconds())
}

func freqRange(start, end, step int) []int {
	var out []int
	for f := start; f <= end; f += step {
		out = append(out, f)
	}
	return out
}

func fiveGHz() []int {
	var out []int
	out = append(out, freqRange(5180, 5240, 20)...)
	out = append(out, freqRange(5260, 5320, 20)...)
	out = append(out, freqRange(5500, 5700, 20)...)
	out = append(out, freqRange(5745, 5825, 20)...)
	return out
}

// OutBaseFor builds the session file prefix inside dir.
func OutBaseFor(dir string, now time.Time) string {
	return filepath.Join(dir, "wardrive-"+now.Format("20060102-150405"))
}

// DefaultFormats enables the full export set.
func DefaultFormats() Formats { return Formats{CSV: true, GPX: true, KML: true, JSONL: true} }

// BandIndex maps a band key ("2.4", "5", "both") to its preset index.
func BandIndex(key string) int {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "5", "5g", "5ghz":
		return 1
	case "both", "all":
		return 2
	default:
		return 0
	}
}
