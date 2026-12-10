package wifi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// CrackEngine selects the on-device WPA cracker.
type CrackEngine int

const (
	CrackAuto CrackEngine = iota
	CrackHashcat
	CrackAircrack
)

func (e CrackEngine) String() string {
	switch e {
	case CrackHashcat:
		return "hashcat"
	case CrackAircrack:
		return "aircrack"
	default:
		return "Auto"
	}
}

// CycleCrackEngine steps through the available engines.
func CycleCrackEngine(cur CrackEngine, delta int) CrackEngine {
	return CrackEngine((int(cur) + delta + 3) % 3)
}

// CrackConfig describes one on-device handshake crack.
type CrackConfig struct {
	Capture    string
	Wordlist   string
	Engine     CrackEngine
	WorkDir    string
	CaptureDir string
	Timeout    time.Duration
}

// CrackResult reports the recovered passphrase (empty when exhausted).
type CrackResult struct {
	Capture  string
	Wordlist string
	Engine   string
	HashFile string
	Password string
	Lines    []string
	Canceled bool
}

// Capture extensions the cracker accepts.
var crackCaptureExts = map[string]bool{
	".pcap": true, ".pcapng": true, ".cap": true, ".22000": true, ".hccapx": true,
}

// ListCaptures returns capture files newest-first.
func ListCaptures(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type item struct {
		name string
		mod  time.Time
	}
	var out []item
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if !crackCaptureExts[ext] {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, item{name: e.Name(), mod: info.ModTime()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mod.After(out[j].mod) })
	names := make([]string, 0, len(out))
	for _, it := range out {
		names = append(names, it.name)
	}
	return names
}

// ListWordlists returns user wordlist filenames in dir (*.txt).
func ListWordlists(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".txt") {
			continue
		}
		if e.Name() == "common-3k.txt" {
			continue // generated built-in list is exposed as "Common 3k"
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// BuiltinWordlistName is the virtual list shown first in the picker.
const BuiltinWordlistName = "Common 3k"

// commonSeeds are the word stems expanded into the built-in list. It covers
// the classic leaked-password top hits and the default credentials shipped by
// common routers/ISPs.
var commonSeeds = []string{
	"password", "123456", "12345678", "123456789", "1234567890", "qwerty", "qwerty123",
	"admin", "admin123", "administrator", "root", "toor", "letmein", "welcome", "monkey",
	"dragon", "iloveyou", "sunshine", "princess", "football", "baseball", "abc123",
	"master", "shadow", "superman", "michael", "jennifer", "trustno1", "hello",
	"freedom", "whatever", "starwars", "computer", "internet", "password1", "passw0rd",
	"p@ssw0rd", "secret", "access", "guest", "user", "test", "changeme", "default",
	"support", "service", "cisco", "netgear", "linksys", "dlink", "tplink", "tp-link",
	"ubnt", "ubiquiti", "xfinity", "spectrum", "virgin", "belkin", "asus", "huawei",
	"zyxel", "mikrotik", "arris", "motorola", "comcast", "verizon", "fios", "att",
	"sky", "bt", "fritz", "vodafone", "orange", "sfr", "freebox", "livebox",
	"router", "wireless", "wifi", "internet1", "home", "house", "family", "love",
	"god", "jesus", "angel", "baby", "soccer", "hockey", "liverpool", "chelsea",
	"arsenal", "barcelona", "madrid", "matrix", "ninja", "pokemon", "minecraft",
	"summer", "winter", "spring", "autumn", "january", "december", "monday",
	"qazwsx", "1q2w3e4r", "1qaz2wsx", "zaq12wsx", "asdfgh", "zxcvbn", "qwertyuiop",
	"111111", "000000", "121212", "112233", "654321", "666666", "888888", "999999",
	"123123", "123321", "159753", "147258", "987654321", "abc12345", "abcd1234",
	"password123", "password12", "adminadmin", "rootroot", "guest123", "test123",
	"internet123", "welcome123", "letmein123", "changeme123", "default123",
	"metallica", "nirvana", "eminem", "rihanna", "beyonce", "madonna", "elvis",
	"charlie", "donald", "hunter", "buster", "snoopy", "cookie", "pepper",
}

// EnsureBuiltinWordlist writes the generated common list once and returns its
// path. The list stays on-device; nothing is downloaded.
func EnsureBuiltinWordlist(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "common-3k.txt")
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		return path, nil
	}
	var b strings.Builder
	b.WriteString("# CZHax built-in WPA candidate list (generated)\n")
	suffixes := []string{
		"", "1", "12", "123", "1234", "12345", "123456", "12345678",
		"2023", "2024", "2025", "2026", "!", "@", "#", "01", "007", "69",
	}
	seen := make(map[string]bool, 6000)
	add := func(s string) {
		if len(s) < 8 || len(s) > 63 || seen[s] {
			return
		}
		seen[s] = true
		b.WriteString(s)
		b.WriteByte('\n')
	}
	for _, base := range commonSeeds {
		add(base)
		for _, suf := range suffixes {
			add(base + suf)
		}
		upper := strings.ToUpper(base[:1]) + base[1:]
		add(upper)
		for _, suf := range suffixes[:12] {
			add(upper + suf)
		}
	}
	// A compact block of numeric defaults (8 digits, 0000xxxx and 1234xxxx).
	for i := 0; i < 200; i++ {
		add(fmt.Sprintf("%08d", i))
		add(fmt.Sprintf("1234%04d", i))
		add(fmt.Sprintf("0000%04d", i))
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// ConvertCapture produces a hashcat 22000 file for a capture. It returns the
// capture itself when it is already in 22000 format.
func ConvertCapture(ctx context.Context, capture, outDir string) (string, error) {
	ext := strings.ToLower(filepath.Ext(capture))
	if ext == ".22000" {
		return capture, nil
	}
	bin := FindCrackTool("hcxpcapngtool")
	if bin == "" {
		return "", errors.New("hcxpcapngtool not installed (install hcxtools)")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(outDir, strings.TrimSuffix(filepath.Base(capture), filepath.Ext(capture))+".22000")
	cmd := exec.CommandContext(ctx, bin, "-o", out, capture)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		msg := lastNonEmptyLine(string(raw))
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("convert: %s", msg)
	}
	if st, serr := os.Stat(out); serr != nil || st.Size() == 0 {
		return "", errors.New("no WPA handshake or PMKID in capture")
	}
	return out, nil
}

// FindCrackTool locates a cracker/converter.
func FindCrackTool(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, dir := range []string{"/usr/bin", "/usr/local/bin", "/bin", "/usr/sbin", "/sbin"} {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

// hashcatMinRAMMB is the practical floor for hashcat + pocl on this class of
// device. The 512 MB Cardputer Zero cannot hold the OpenCL compiler working
// set, so Auto falls back to aircrack-ng there.
const hashcatMinRAMMB = 900

// TotalRAMMB reads MemTotal from /proc/meminfo (0 when unavailable).
func TotalRAMMB() int64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "MemTotal:" {
			kb, err := strconv.ParseInt(fields[1], 10, 64)
			if err == nil {
				return kb / 1024
			}
		}
	}
	return 0
}

// HashcatViable reports whether this device has enough RAM for hashcat.
func HashcatViable() bool {
	mb := TotalRAMMB()
	return mb == 0 || mb >= hashcatMinRAMMB
}

// DefaultCrackEngine picks hashcat when it fits in RAM, otherwise aircrack-ng.
func DefaultCrackEngine() CrackEngine {
	if FindCrackTool("hashcat") != "" && HashcatViable() {
		return CrackHashcat
	}
	if FindCrackTool("aircrack-ng") != "" {
		return CrackAircrack
	}
	if FindCrackTool("hashcat") != "" {
		return CrackHashcat
	}
	return CrackAuto
}

// RunCrack converts the capture and runs hashcat (falling back to aircrack-ng
// when Auto is selected and hashcat cannot start), streaming tool output.
func RunCrack(ctx context.Context, cfg CrackConfig, onLine func(string)) (CrackResult, error) {
	if strings.TrimSpace(cfg.Capture) == "" {
		return CrackResult{}, errors.New("no capture selected")
	}
	if st, err := os.Stat(cfg.Capture); err != nil || st.IsDir() {
		return CrackResult{}, errors.New("capture not found")
	}
	if strings.TrimSpace(cfg.Wordlist) == "" {
		return CrackResult{}, errors.New("no wordlist selected")
	}
	res := CrackResult{Capture: filepath.Base(cfg.Capture), Wordlist: filepath.Base(cfg.Wordlist)}
	var emitMu sync.Mutex
	emit := func(line string) {
		if onLine == nil {
			return
		}
		line = strings.TrimSpace(line)
		if line == "" {
			return
		}
		emitMu.Lock()
		res.Lines = append(res.Lines, line)
		if len(res.Lines) > 200 {
			res.Lines = res.Lines[len(res.Lines)-200:]
		}
		emitMu.Unlock()
		onLine(line)
	}

	hash, err := ConvertCapture(ctx, cfg.Capture, cfg.CaptureDir)
	if err != nil {
		return res, err
	}
	res.HashFile = filepath.Base(hash)
	emit("Hash " + res.HashFile)

	engine := cfg.Engine
	if engine == CrackAuto {
		engine = DefaultCrackEngine()
		if engine == CrackAuto {
			return res, errors.New("hashcat/aircrack-ng not installed")
		}
	}
	if engine == CrackHashcat && !HashcatViable() {
		return res, fmt.Errorf("hashcat needs %d MB RAM (use aircrack-ng with a pcap)", hashcatMinRAMMB)
	}
	if engine == CrackAircrack && strings.EqualFold(filepath.Ext(cfg.Capture), ".22000") {
		return res, errors.New("22000 captures need hashcat; select a pcap/pcapng for aircrack-ng")
	}
	res.Engine = engine.String()
	emit("Engine " + res.Engine)

	switch engine {
	case CrackHashcat:
		pass, runErr := runHashcat(ctx, cfg, hash, emit)
		res.Password = pass
		if pass != "" {
			return res, nil
		}
		if runErr != nil && cfg.Engine == CrackAuto {
			if ac := FindCrackTool("aircrack-ng"); ac != "" {
				emit("hashcat failed · trying aircrack-ng")
				pass2, err2 := runAircrack(ctx, cfg.Capture, cfg.Wordlist, emit)
				res.Engine = "aircrack"
				res.Password = pass2
				if pass2 != "" || err2 == nil {
					return res, err2
				}
			}
		}
		return res, runErr
	case CrackAircrack:
		pass, runErr := runAircrack(ctx, cfg.Capture, cfg.Wordlist, emit)
		res.Password = pass
		return res, runErr
	}
	return res, errors.New("unknown crack engine")
}

func runHashcat(ctx context.Context, cfg CrackConfig, hash string, emit func(string)) (string, error) {
	bin := FindCrackTool("hashcat")
	if bin == "" {
		return "", errors.New("hashcat not installed")
	}
	outDir := cfg.CaptureDir
	if outDir == "" {
		outDir = cfg.WorkDir
	}
	_ = os.MkdirAll(outDir, 0o755)
	outFile := filepath.Join(outDir, "hashcat-out-"+time.Now().Format("20060102-150405")+".txt")
	pot := filepath.Join(outDir, "hashcat.potfile")
	args := []string{
		"-m", "22000", "-a", "0",
		"--force",
		"--status", "--status-timer", "2",
		"--potfile-path", pot,
		"-o", outFile,
		"--outfile-format", "2",
		hash, cfg.Wordlist,
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(os.Environ(),
		"POCL_MAX_PTHREAD_COUNT=1",
		"POCL_CACHE_DIR="+filepath.Join(outDir, "pocl-cache"),
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		return "", err
	}
	var mu sync.Mutex
	var lastErr string
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 4096), 256*1024)
		for sc.Scan() {
			emit(sc.Text())
		}
	}()
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 0, 4096), 256*1024)
		for sc.Scan() {
			line := sc.Text()
			mu.Lock()
			if strings.TrimSpace(line) != "" {
				lastErr = line
			}
			mu.Unlock()
			emit(line)
		}
	}()
	waitErr := cmd.Wait()
	wg.Wait()
	pass := readFirstLine(outFile)
	if pass != "" {
		_ = os.Remove(outFile)
		return pass, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) && ee.ExitCode() == 1 {
			return "", nil // exhausted, not a failure
		}
		mu.Lock()
		msg := lastErr
		mu.Unlock()
		if msg == "" {
			msg = waitErr.Error()
		}
		return "", errors.New(msg)
	}
	return "", nil
}

func runAircrack(ctx context.Context, capture, wordlist string, emit func(string)) (string, error) {
	bin := FindCrackTool("aircrack-ng")
	if bin == "" {
		return "", errors.New("aircrack-ng not installed")
	}
	cmd := exec.CommandContext(ctx, bin, "-q", "-w", wordlist, capture)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		return "", err
	}
	var wg sync.WaitGroup
	var key string
	var mu sync.Mutex
	scan := func(sc *bufio.Scanner) {
		defer wg.Done()
		sc.Buffer(make([]byte, 0, 4096), 256*1024)
		for sc.Scan() {
			line := sc.Text()
			emit(line)
			if i := strings.Index(line, "KEY FOUND!"); i >= 0 {
				rest := line[i:]
				if open := strings.IndexByte(rest, '['); open >= 0 {
					if close := strings.IndexByte(rest[open:], ']'); close > 0 {
						mu.Lock()
						key = strings.TrimSpace(rest[open+1 : open+close])
						mu.Unlock()
					}
				}
			}
		}
	}
	wg.Add(2)
	go scan(bufio.NewScanner(stdout))
	go scan(bufio.NewScanner(stderr))
	waitErr := cmd.Wait()
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if key != "" {
		return key, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if waitErr != nil {
		return "", waitErr
	}
	return "", nil
}

func readFirstLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" {
			return line
		}
	}
	return ""
}

// FormatCrackResult is a one-line outcome for the status bar.
func FormatCrackResult(res CrackResult) string {
	if res.Password != "" {
		return "Key " + strconv.Quote(res.Password)
	}
	return "No key in wordlist"
}
