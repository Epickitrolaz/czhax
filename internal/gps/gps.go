// Package gps speaks NMEA 0183 to the CardputerZero Grove GNSS receiver.
//
// The M5Stack Grove GNSS module (ATGM336H) sits behind the HY2.0-4P port in
// UART mode: GPIO4 (grove_fun) low, grove_5v_out on, and NMEA on /dev/ttyS0 at
// 115200 8N1. The package keeps a live, mutex-protected fix so the UI can read
// it on every frame without ever blocking on the serial port.
package gps

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// DefaultDevice is the CardputerZero Grove UART.
	DefaultDevice = "/dev/ttyS0"
	// DefaultBaud is the ATGM336H factory rate.
	DefaultBaud = 115200

	// GroveFunLED selects the Grove port function (0 = UART, 255 = I2C1).
	GroveFunLED = "/sys/class/leds/grove_fun/brightness"
	// GroveRailLED gates the Grove 5V rail.
	GroveRailLED = "/sys/class/leds/grove_5v_out/brightness"
)

// Fix is the latest combined position solution.
type Fix struct {
	Valid   bool
	Quality int // GGA fix quality: 0 none, 1 GPS, 2 DGPS, 4 RTK, 5 float, 6 dead reckoning
	Sats    int // satellites used in the solution (GGA)
	InView  int // satellites in view (GSV)

	Lat, Lon float64
	HasPos   bool

	AltM   float64
	HasAlt bool

	GeoidM float64
	HDOP   float64
	VDOP   float64
	PDOP   float64

	SpeedKmh  float64
	CourseDeg float64

	UTC        time.Time
	LastUpdate time.Time

	Antenna string
}

// Age returns how long ago the last sentence that touched the fix arrived.
func (f Fix) Age(now time.Time) time.Duration {
	if f.LastUpdate.IsZero() {
		return 0
	}
	return now.Sub(f.LastUpdate)
}

// QualityLabel renders the fix quality in wardriving terms.
func (f Fix) QualityLabel() string {
	switch f.Quality {
	case 0:
		return "no fix"
	case 1:
		return "GPS"
	case 2:
		return "DGPS"
	case 3:
		return "PPS"
	case 4:
		return "RTK"
	case 5:
		return "RTK float"
	case 6:
		return "DR"
	default:
		return "quality " + strconv.Itoa(f.Quality)
	}
}

// Snapshot is a full copy of the receiver state, safe to read concurrently.
type Snapshot struct {
	Fix       Fix
	Device    string
	Baud      int
	Sentences map[string]int
	Total     int
	Bad       int
	Bytes     int64
	Err       string
	Warn      string
	Open      bool
}

// Parser turns NMEA lines into a Fix. It is not goroutine safe; Reader guards it.
type Parser struct {
	Fix       Fix
	Sentences map[string]int
	Total     int
	Bad       int

	gsv       map[string]int
	haveDate  time.Time
	lastError string
}

// NewParser returns a parser with initialised counters.
func NewParser() *Parser {
	return &Parser{Sentences: map[string]int{}, gsv: map[string]int{}}
}

// Feed consumes one NMEA sentence. It reports whether the position solution
// changed (a fix-bearing sentence was accepted).
func (p *Parser) Feed(raw string) bool {
	line := strings.TrimSpace(raw)
	if line == "" {
		return false
	}
	if !strings.HasPrefix(line, "$") {
		return false
	}
	p.Total++
	if !checksumOK(line) {
		p.Bad++
		p.lastError = "checksum"
		return false
	}
	body := line[1:]
	if i := strings.IndexByte(body, '*'); i >= 0 {
		body = body[:i]
	}
	fields := strings.Split(body, ",")
	if len(fields) < 2 {
		return false
	}
	talker := fields[0]
	kind := ""
	if len(talker) >= 5 {
		kind = talker[len(talker)-3:]
	}
	p.Sentences[kind]++
	now := time.Now()

	switch kind {
	case "GGA":
		return p.feedGGA(fields, now)
	case "RMC":
		return p.feedRMC(fields, now)
	case "GSA":
		p.feedGSA(fields, now)
	case "GSV":
		p.feedGSV(talker, fields, now)
	case "VTG":
		p.feedVTG(fields, now)
	case "GLL":
		p.feedGLL(fields, now)
	case "ZDA":
		p.feedZDA(fields, now)
	case "TXT":
		if len(fields) >= 5 {
			txt := strings.TrimSpace(strings.Join(fields[4:], ","))
			if txt != "" {
				p.Fix.Antenna = txt
			}
		}
	}
	return false
}

func (p *Parser) feedGGA(f []string, now time.Time) bool {
	if len(f) < 10 {
		return false
	}
	changed := false
	if q, err := strconv.Atoi(strings.TrimSpace(f[6])); err == nil {
		p.Fix.Quality = q
		p.Fix.Valid = q > 0
		changed = true
	}
	if sats, err := strconv.Atoi(strings.TrimSpace(f[7])); err == nil {
		p.Fix.Sats = sats
	}
	if hdop, err := parseFloat(f[8]); err == nil && hdop > 0 {
		p.Fix.HDOP = hdop
	}
	if lat, ok := parseCoord(f[2], f[3]); ok {
		p.Fix.Lat = lat
		p.Fix.HasPos = true
		changed = true
	}
	if lon, ok := parseCoord(f[4], f[5]); ok {
		p.Fix.Lon = lon
		p.Fix.HasPos = true
		changed = true
	}
	if alt, err := parseFloat(f[9]); err == nil && f[9] != "" {
		p.Fix.AltM = alt
		p.Fix.HasAlt = true
	}
	if len(f) > 11 {
		if geoid, err := parseFloat(f[11]); err == nil && f[11] != "" {
			p.Fix.GeoidM = geoid
		}
	}
	if t, ok := parseNMEATime(f[1], now); ok {
		p.Fix.UTC = t
	}
	p.touch(now)
	return changed
}

func (p *Parser) feedRMC(f []string, now time.Time) bool {
	if len(f) < 9 {
		return false
	}
	status := strings.TrimSpace(f[2])
	p.Fix.Valid = strings.EqualFold(status, "A")

	var date time.Time
	if len(f) > 9 {
		date = parseNMEADate(f[9])
		if !date.IsZero() {
			p.haveDate = date
		}
	}
	if lat, ok := parseCoord(f[3], f[4]); ok {
		p.Fix.Lat = lat
		p.Fix.HasPos = true
	}
	if lon, ok := parseCoord(f[5], f[6]); ok {
		p.Fix.Lon = lon
		p.Fix.HasPos = true
	}
	if knots, err := parseFloat(f[7]); err == nil && f[7] != "" {
		p.Fix.SpeedKmh = knots * 1.852
	}
	if course, err := parseFloat(f[8]); err == nil && f[8] != "" {
		p.Fix.CourseDeg = course
	}
	if t, ok := parseNMEATime(f[1], now); ok {
		p.Fix.UTC = t
		if !p.haveDate.IsZero() {
			p.Fix.UTC = time.Date(p.haveDate.Year(), p.haveDate.Month(), p.haveDate.Day(),
				t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
		}
	}
	if p.Fix.Quality == 0 && p.Fix.Valid {
		p.Fix.Quality = 1
	}
	p.touch(now)
	return true
}

func (p *Parser) feedGSA(f []string, now time.Time) {
	if len(f) < 3 {
		return
	}
	if len(f) >= 18 {
		if v, err := parseFloat(f[15]); err == nil && f[15] != "" {
			p.Fix.PDOP = v
		}
		if v, err := parseFloat(f[16]); err == nil && f[16] != "" {
			p.Fix.HDOP = v
		}
		if v, err := parseFloat(f[17]); err == nil && f[17] != "" {
			p.Fix.VDOP = v
		}
	}
	p.touch(now)
}

func (p *Parser) feedGSV(talker string, f []string, now time.Time) {
	if len(f) < 4 {
		return
	}
	if inView, err := strconv.Atoi(strings.TrimSpace(f[3])); err == nil {
		p.gsv[talker] = inView
		total := 0
		for _, v := range p.gsv {
			total += v
		}
		p.Fix.InView = total
	}
	p.touch(now)
}

func (p *Parser) feedVTG(f []string, now time.Time) {
	if len(f) >= 2 {
		if v, err := parseFloat(f[1]); err == nil && f[1] != "" {
			p.Fix.CourseDeg = v
		}
	}
	if len(f) >= 8 {
		if v, err := parseFloat(f[7]); err == nil && f[7] != "" {
			p.Fix.SpeedKmh = v
		}
	} else if len(f) >= 6 {
		if knots, err := parseFloat(f[5]); err == nil && f[5] != "" {
			p.Fix.SpeedKmh = knots * 1.852
		}
	}
	p.touch(now)
}

func (p *Parser) feedGLL(f []string, now time.Time) {
	if len(f) < 6 {
		return
	}
	if lat, ok := parseCoord(f[1], f[2]); ok {
		p.Fix.Lat = lat
		p.Fix.HasPos = true
	}
	if lon, ok := parseCoord(f[3], f[4]); ok {
		p.Fix.Lon = lon
		p.Fix.HasPos = true
	}
	if t, ok := parseNMEATime(f[5], now); ok {
		p.Fix.UTC = t
	}
	p.touch(now)
}

func (p *Parser) feedZDA(f []string, now time.Time) {
	if len(f) < 5 {
		return
	}
	day, err1 := strconv.Atoi(strings.TrimSpace(f[2]))
	month, err2 := strconv.Atoi(strings.TrimSpace(f[3]))
	year, err3 := strconv.Atoi(strings.TrimSpace(f[4]))
	if err1 == nil && err2 == nil && err3 == nil && day > 0 && month > 0 && year > 0 {
		p.haveDate = time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
		if t, ok := parseNMEATime(f[1], now); ok {
			p.Fix.UTC = time.Date(year, time.Month(month), day, t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
		}
	}
	p.touch(now)
}

func (p *Parser) touch(now time.Time) {
	p.Fix.LastUpdate = now
}

// Reader owns the serial port and refreshes a parser from a goroutine.
type Reader struct {
	device string
	baud   int

	mu        sync.Mutex
	parser    *Parser
	bytes     int64
	lastErr   string
	warn      string
	opened    bool
	enabledBy bool

	f    *os.File
	done chan struct{}
	wg   sync.WaitGroup
	clos atomic.Bool
}

// PrepareHardware switches the Grove port to UART mode and powers its rail.
// Missing sysfs nodes are ignored so the package still works off-device.
func PrepareHardware() (enabled bool, warn string, err error) {
	// GPIO4 low selects UART for the HY2.0-4P port.
	if _, statErr := os.Stat(GroveFunLED); statErr == nil {
		_ = os.WriteFile(GroveFunLED, []byte("0\n"), 0o644)
	}
	raw, readErr := os.ReadFile(GroveRailLED)
	if readErr != nil {
		return false, "", nil
	}
	cur := strings.TrimSpace(string(raw))
	if cur != "" && cur != "0" {
		return false, "", nil
	}
	if writeErr := os.WriteFile(GroveRailLED, []byte("255\n"), 0o644); writeErr != nil {
		return false, "", fmt.Errorf("enable Grove 5V (%s): %w", GroveRailLED, writeErr)
	}
	time.Sleep(150 * time.Millisecond)
	return true, "", nil
}

// ConsoleConflict reports a boot console squatting on the GNSS UART.
func ConsoleConflict() string {
	for _, path := range []string{"/proc/cmdline", "/proc/consoles"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		text := string(raw)
		for _, needle := range []string{"console=ttyS0", "console=serial0", "ttyS0 "} {
			if strings.Contains(text, needle) {
				return "remove \"console=ttyS0,115200\" from /boot/firmware/cmdline.txt and reboot"
			}
		}
	}
	return ""
}

// Open prepares the Grove rail, configures the UART and starts reading.
func Open(device string, baud int) (*Reader, error) {
	if strings.TrimSpace(device) == "" {
		device = DefaultDevice
	}
	if baud <= 0 {
		baud = DefaultBaud
	}
	if reason := ConsoleConflict(); reason != "" {
		return nil, errors.New(reason)
	}
	enabled, warn, err := PrepareHardware()
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(device, os.O_RDONLY|unix.O_NOCTTY, 0)
	if err != nil {
		if enabled {
			_ = os.WriteFile(GroveRailLED, []byte("0\n"), 0o644)
		}
		return nil, fmt.Errorf("open %s: %w", device, err)
	}
	if err := configure(f, baud); err != nil {
		_ = f.Close()
		if enabled {
			_ = os.WriteFile(GroveRailLED, []byte("0\n"), 0o644)
		}
		return nil, err
	}
	r := &Reader{
		device:    device,
		baud:      baud,
		parser:    NewParser(),
		warn:      warn,
		opened:    true,
		enabledBy: enabled,
		f:         f,
		done:      make(chan struct{}),
	}
	r.wg.Add(1)
	go r.loop()
	return r, nil
}

// OpenDefault opens the CardputerZero Grove GNSS port.
func OpenDefault() (*Reader, error) { return Open(DefaultDevice, DefaultBaud) }

func configure(f *os.File, baud int) error {
	fd := int(f.Fd())
	flag, ok := baudFlag(baud)
	if !ok {
		return fmt.Errorf("unsupported baud rate %d", baud)
	}
	term, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return fmt.Errorf("tcgetattr: %w", err)
	}
	t := *term
	t.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	t.Oflag &^= unix.OPOST
	t.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	t.Cflag &^= unix.CSIZE | unix.PARENB | unix.CSTOPB
	t.Cflag |= unix.CS8 | unix.CLOCAL | unix.CREAD | flag
	t.Cflag = (t.Cflag &^ unix.CBAUD) | flag
	t.Cc[unix.VMIN] = 1
	t.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &t); err != nil {
		return fmt.Errorf("tcsetattr: %w", err)
	}
	_ = unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIOFLUSH)
	return nil
}

func baudFlag(baud int) (uint32, bool) {
	switch baud {
	case 4800:
		return uint32(unix.B4800), true
	case 9600:
		return uint32(unix.B9600), true
	case 19200:
		return uint32(unix.B19200), true
	case 38400:
		return uint32(unix.B38400), true
	case 57600:
		return uint32(unix.B57600), true
	case 115200:
		return uint32(unix.B115200), true
	case 230400:
		return uint32(unix.B230400), true
	case 460800:
		return uint32(unix.B460800), true
	case 921600:
		return uint32(unix.B921600), true
	}
	return 0, false
}

func (r *Reader) loop() {
	defer r.wg.Done()
	br := bufio.NewReaderSize(r.f, 4096)
	for {
		if r.clos.Load() {
			return
		}
		_ = r.f.SetReadDeadline(time.Now().Add(2 * time.Second))
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			r.mu.Lock()
			r.bytes += int64(len(line))
			r.parser.Feed(line)
			r.mu.Unlock()
		}
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				continue
			}
			if r.clos.Load() || errors.Is(err, io.EOF) {
				return
			}
			r.mu.Lock()
			r.lastErr = err.Error()
			r.mu.Unlock()
			time.Sleep(250 * time.Millisecond)
		}
	}
}

// Snapshot returns a consistent copy of the receiver state.
func (r *Reader) Snapshot() Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	sents := make(map[string]int, len(r.parser.Sentences))
	for k, v := range r.parser.Sentences {
		sents[k] = v
	}
	return Snapshot{
		Fix:       r.parser.Fix,
		Device:    r.device,
		Baud:      r.baud,
		Sentences: sents,
		Total:     r.parser.Total,
		Bad:       r.parser.Bad,
		Bytes:     r.bytes,
		Err:       r.lastErr,
		Warn:      r.warn,
		Open:      r.opened,
	}
}

// Device returns the configured serial path.
func (r *Reader) Device() string { return r.device }

// Close stops the reader and releases the Grove rail if this reader enabled it.
func (r *Reader) Close() error {
	if r == nil {
		return nil
	}
	r.clos.Store(true)
	r.mu.Lock()
	r.opened = false
	r.mu.Unlock()
	if r.f != nil {
		_ = r.f.Close()
	}
	r.wg.Wait()
	if r.enabledBy {
		_ = os.WriteFile(GroveRailLED, []byte("0\n"), 0o644)
	}
	return nil
}

// checksumOK validates the "*hh" trailing checksum of an NMEA sentence.
func checksumOK(line string) bool {
	star := strings.IndexByte(line, '*')
	if star < 0 || star+3 > len(line) {
		return false
	}
	want, err := strconv.ParseUint(line[star+1:star+3], 16, 8)
	if err != nil {
		return false
	}
	var sum byte
	for i := 1; i < star; i++ {
		sum ^= line[i]
	}
	return sum == byte(want)
}

func parseCoord(v, hemi string) (float64, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	dot := strings.IndexByte(v, '.')
	degDigits := dot - 2
	if dot < 0 {
		degDigits = len(v) - 2
	}
	if degDigits <= 0 {
		return 0, false
	}
	deg, err := strconv.ParseFloat(v[:degDigits], 64)
	if err != nil {
		return 0, false
	}
	min, err := strconv.ParseFloat(v[degDigits:], 64)
	if err != nil {
		return 0, false
	}
	out := deg + min/60
	h := strings.ToUpper(strings.TrimSpace(hemi))
	if h == "S" || h == "W" {
		out = -out
	}
	if math.IsNaN(out) || math.Abs(out) > 180 {
		return 0, false
	}
	return out, true
}

func parseFloat(v string) (float64, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, errors.New("empty")
	}
	return strconv.ParseFloat(v, 64)
}

func parseNMEATime(v string, now time.Time) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if len(v) < 6 {
		return time.Time{}, false
	}
	hh, err1 := strconv.Atoi(v[0:2])
	mm, err2 := strconv.Atoi(v[2:4])
	ss, err3 := strconv.Atoi(v[4:6])
	if err1 != nil || err2 != nil || err3 != nil {
		return time.Time{}, false
	}
	nsec := 0
	if dot := strings.IndexByte(v, '.'); dot >= 0 {
		frac := v[dot+1:]
		for len(frac) < 9 {
			frac += "0"
		}
		if n, err := strconv.Atoi(frac[:9]); err == nil {
			nsec = n
		}
	}
	return time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), hh, mm, ss, nsec, time.UTC), true
}

func parseNMEADate(v string) time.Time {
	v = strings.TrimSpace(v)
	if len(v) < 6 {
		return time.Time{}
	}
	day, err1 := strconv.Atoi(v[0:2])
	month, err2 := strconv.Atoi(v[2:4])
	year, err3 := strconv.Atoi(v[4:6])
	if err1 != nil || err2 != nil || err3 != nil {
		return time.Time{}
	}
	if year < 80 {
		year += 2000
	} else {
		year += 1900
	}
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}
