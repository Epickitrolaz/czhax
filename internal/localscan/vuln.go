package localscan

import (
	"bufio"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// maxVulnHosts bounds a subnet audit so an unattended scan cannot run for an
// hour on a /22. Discovery still reports every live host.
const maxVulnHosts = 24

// VulnFinding is one actionable result from an NSE script.
type VulnFinding struct {
	Host     string
	Port     int
	Protocol string
	Service  string
	Script   string
	Severity string
	Title    string
	Detail   string
	CVEs     []string
}

// SeverityRank orders findings for display (critical first).
func SeverityRank(sev string) int {
	switch strings.ToUpper(sev) {
	case "CRIT":
		return 4
	case "HIGH":
		return 3
	case "MED":
		return 2
	case "LOW":
		return 1
	default:
		return 0
	}
}

// Target returns "host:port" or the bare host for host-level scripts.
func (f VulnFinding) Target() string {
	if f.Port > 0 {
		return fmt.Sprintf("%s:%d", f.Host, f.Port)
	}
	return f.Host
}

// Line is the compact list row detail.
func (f VulnFinding) Line() string {
	if f.Detail != "" {
		return firstLine(f.Detail)
	}
	return f.Title
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// VulnConfig configures a discovery + NSE vulnerability audit.
type VulnConfig struct {
	Target string
	Iface  string
	// Hosts skips the discovery phase when non-empty (a previous scan result).
	Hosts   []string
	Timeout time.Duration
}

// VulnProgress streams phase, host and finding updates to the TUI.
type VulnProgress struct {
	Phase    string
	Percent  float64
	HasPct   bool
	Line     string
	Hosts    []Host
	Findings []VulnFinding
}

// VulnResult is the complete audit.
type VulnResult struct {
	Target   string
	Hosts    []Host
	Findings []VulnFinding
	Command  string
	Canceled bool
	Scanned  int
	Skipped  int
}

// RunVulnScan discovers live hosts (unless supplied) and runs the nmap `vuln`
// category plus HTTP metadata scripts against them.
func RunVulnScan(ctx context.Context, cfg VulnConfig, onProgress func(VulnProgress)) (VulnResult, error) {
	nmapBin := FindNmap()
	if nmapBin == "" {
		return VulnResult{}, errors.New("nmap not installed (run: sudo apt install nmap)")
	}
	target := strings.TrimSpace(cfg.Target)
	if target == "" {
		return VulnResult{}, errors.New("no audit target")
	}
	res := VulnResult{Target: target}
	emit := func(p VulnProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}

	targets := append([]string(nil), cfg.Hosts...)
	if net.ParseIP(target) != nil {
		// An explicit single-host target always wins over the subnet scan list.
		targets = []string{target}
	}
	if len(targets) == 0 {
		if ip := net.ParseIP(target); ip != nil {
			targets = []string{target}
		} else {
			emit(VulnProgress{Phase: "discover", Line: "Discovering live hosts…"})
			disc, err := RunScan(ctx, ScanRequest{Iface: cfg.Iface, Target: target, Mode: ScanDiscovery}, func(p ScanProgress) {
				emit(VulnProgress{Phase: "discover", Percent: p.Percent, HasPct: p.HasPct, Line: p.Line, Hosts: p.Hosts})
			})
			if err != nil && ctx.Err() == nil {
				return res, err
			}
			if ctx.Err() != nil {
				res.Canceled = true
				return res, ctx.Err()
			}
			res.Hosts = disc.Hosts
			for _, h := range disc.Hosts {
				targets = append(targets, h.IP)
			}
			if len(targets) == 0 {
				return res, nil
			}
		}
	} else {
		// Hosts were supplied: keep the host objects if the caller had them.
		for _, ip := range targets {
			res.Hosts = append(res.Hosts, Host{IP: ip, Status: "up"})
		}
	}

	res.Hosts = mergeHostIPs(res.Hosts, targets)
	res.Scanned = min(len(targets), maxVulnHosts)
	res.Skipped = max(0, len(targets)-maxVulnHosts)
	if res.Skipped > 0 {
		targets = targets[:maxVulnHosts]
		emit(VulnProgress{Phase: "scan", Line: fmt.Sprintf("Limiting audit to %d hosts", len(targets))})
	}

	priv := hasPasswordlessSudo()
	args := nmapScriptArgs(priv, targets, cfg.Timeout)
	res.Command = "nmap " + strings.Join(args, " ")
	bin := nmapBin
	runArgs := args
	if os.Geteuid() != 0 && priv {
		bin = resolveBin("sudo")
		runArgs = append([]string{"-n", nmapBin}, args...)
	}

	cmd := exec.CommandContext(ctx, bin, runArgs...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
	cmd.WaitDelay = 3 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return res, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return res, err
	}
	if err := cmd.Start(); err != nil {
		return res, err
	}

	var mu sync.Mutex
	var xmlBuf strings.Builder
	var lastErr string
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := make([]byte, 8192)
		for {
			n, rerr := stdout.Read(buf)
			if n > 0 {
				mu.Lock()
				xmlBuf.Write(buf[:n])
				mu.Unlock()
			}
			if rerr != nil {
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 0, 4096), 256*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			mu.Lock()
			lastErr = line
			mu.Unlock()
			if pct, ok := parseNmapPercent(line); ok {
				emit(VulnProgress{Phase: "scan", Percent: pct, HasPct: true, Line: line})
			} else if strings.Contains(line, "NSE:") || strings.Contains(line, "VULNERABLE") || strings.HasPrefix(line, "Nmap scan report") {
				emit(VulnProgress{Phase: "scan", Line: line})
			}
		}
	}()
	waitErr := cmd.Wait()
	wg.Wait()
	if ctx.Err() != nil {
		res.Canceled = true
		return res, ctx.Err()
	}
	if waitErr != nil {
		mu.Lock()
		msg := lastErr
		mu.Unlock()
		if msg == "" {
			msg = waitErr.Error()
		}
		return res, fmt.Errorf("nmap: %s", msg)
	}

	hosts, findings, err := ParseVulnXML([]byte(xmlBuf.String()))
	if err != nil {
		return res, err
	}
	if len(hosts) > 0 {
		res.Hosts = hosts
	}
	res.Findings = findings
	return res, nil
}

func mergeHostIPs(hosts []Host, ips []string) []Host {
	byIP := make(map[string]Host, len(hosts))
	for _, h := range hosts {
		byIP[h.IP] = h
	}
	out := make([]Host, 0, len(ips))
	for _, ip := range ips {
		if h, ok := byIP[ip]; ok {
			out = append(out, h)
		} else {
			out = append(out, Host{IP: ip, Status: "up"})
		}
	}
	return out
}

func nmapScriptArgs(priv bool, targets []string, timeout time.Duration) []string {
	scriptTimeout := "45s"
	if timeout > 0 {
		secs := int(timeout.Seconds())
		if secs < 10 {
			secs = 10
		}
		scriptTimeout = strconv.Itoa(secs) + "s"
	}
	args := []string{
		"-sV", "--version-light",
		"-Pn", "-n", "-T4",
		"--top-ports", "200",
		"--script", "vuln,http-title,http-enum,http-headers",
		"--script-timeout", scriptTimeout,
		"--stats-every", "2s",
		"-oX", "-",
	}
	if priv {
		args = append(args, "--reason")
	}
	return append(args, targets...)
}

var nmapPctRe = regexp.MustCompile(`About\s+([\d.]+)%\s+done`)

func parseNmapPercent(line string) (float64, bool) {
	m := nmapPctRe.FindStringSubmatch(line)
	if len(m) < 2 {
		return 0, false
	}
	v, err := strconv.ParseFloat(m[1], 64)
	return v, err == nil
}

// ParseVulnXML converts nmap -oX output into hosts and findings.
func ParseVulnXML(data []byte) ([]Host, []VulnFinding, error) {
	var run xmlNmapRun
	if err := xml.Unmarshal(data, &run); err != nil {
		return nil, nil, err
	}
	var hosts []Host
	var findings []VulnFinding
	for _, xh := range run.Hosts {
		h, ok := convertXMLHost(xh)
		if !ok {
			continue
		}
		hosts = append(hosts, h)
		for _, sc := range xh.HostScripts {
			findings = append(findings, findingsFromScript(h.IP, 0, "", sc)...)
		}
		for _, xp := range xh.Ports {
			if !strings.EqualFold(xp.State.State, "open") {
				continue
			}
			for _, sc := range xp.Scripts {
				findings = append(findings, findingsFromScript(h.IP, xp.PortID, xp.Service.Name, sc)...)
			}
		}
	}
	sortHosts(hosts)
	sortFindings(findings)
	return hosts, findings, nil
}

func sortFindings(f []VulnFinding) {
	sort.SliceStable(f, func(i, j int) bool {
		ri, rj := SeverityRank(f[i].Severity), SeverityRank(f[j].Severity)
		if ri != rj {
			return ri > rj
		}
		if f[i].Host != f[j].Host {
			return f[i].Host < f[j].Host
		}
		return f[i].Port < f[j].Port
	})
}

var cveRe = regexp.MustCompile(`CVE-\d{4}-\d{4,}`)
var cvssBeforeCVE = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s+.*?(CVE-\d{4}-\d{4,})`)

// findingsFromScript interprets the common NSE script families used by the
// audit. Unknown informational scripts are ignored to keep the list focused.
func findingsFromScript(host string, port int, service string, sc xmlScript) []VulnFinding {
	id := strings.ToLower(strings.TrimSpace(sc.ID))
	output := strings.TrimSpace(sc.Output)
	base := VulnFinding{
		Host:     host,
		Port:     port,
		Protocol: "tcp",
		Service:  service,
		Script:   sc.ID,
	}
	switch {
	case id == "http-title":
		title := scriptElem(sc, "title")
		if title == "" && output != "" {
			title = firstLine(output)
		}
		if title == "" {
			return nil
		}
		f := base
		f.Severity = "INFO"
		f.Title = "HTTP title"
		f.Detail = title
		return []VulnFinding{f}

	case id == "http-enum":
		var out []VulnFinding
		for _, line := range strings.Split(output, "\n") {
			line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "|"))
			line = strings.TrimSpace(strings.TrimPrefix(line, "_"))
			if !strings.HasPrefix(line, "/") {
				continue
			}
			path, desc := line, ""
			if i := strings.Index(line, ": "); i > 0 {
				path, desc = strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+2:])
			}
			f := base
			f.Severity = "INFO"
			f.Title = "Path " + path
			f.Detail = desc
			if f.Detail == "" {
				f.Detail = "discovered by http-enum"
			}
			out = append(out, f)
		}
		return out

	case id == "http-headers":
		server := ""
		for _, line := range strings.Split(output, "\n") {
			line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "|"))
			low := strings.ToLower(line)
			if strings.HasPrefix(low, "server:") || strings.HasPrefix(low, "x-powered-by:") {
				if server != "" {
					server += " · "
				}
				server += line
			}
		}
		if server == "" {
			return nil
		}
		f := base
		f.Severity = "INFO"
		f.Title = "HTTP headers"
		f.Detail = server
		return []VulnFinding{f}
	}

	cves := uniqueStrings(cveRe.FindAllString(sc.Output, -1))
	if len(cves) > 0 {
		var out []VulnFinding
		for _, cve := range cves {
			f := base
			f.Title = cve
			f.Severity = "HIGH"
			f.Detail = cveDetail(sc.Output, cve)
			f.CVEs = []string{cve}
			out = append(out, f)
		}
		return out
	}

	if strings.Contains(id, "vuln") || strings.Contains(strings.ToUpper(sc.Output), "VULNERABLE") {
		f := base
		f.Severity = "HIGH"
		f.Title = humanizeScript(id)
		f.Detail = output
		if f.Detail == "" {
			f.Detail = "NSE reported a vulnerability"
		}
		return []VulnFinding{f}
	}
	return nil
}

func scriptElem(sc xmlScript, key string) string {
	var walk func(elems []xmlScriptElem, tables []xmlScriptTable) string
	walk = func(elems []xmlScriptElem, tables []xmlScriptTable) string {
		for _, e := range elems {
			if strings.EqualFold(e.Key, key) && strings.TrimSpace(e.Text) != "" {
				return strings.TrimSpace(e.Text)
			}
		}
		for _, t := range tables {
			if v := walk(t.Elems, t.Tables); v != "" {
				return v
			}
		}
		return ""
	}
	return walk(sc.Elems, sc.Tables)
}

func cveDetail(output, cve string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "|"))
		if strings.Contains(line, cve) {
			return line
		}
	}
	return cve
}

func humanizeScript(id string) string {
	id = strings.ReplaceAll(id, "-", " ")
	if id == "" {
		return "Finding"
	}
	return strings.ToUpper(id[:1]) + id[1:]
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.ToUpper(strings.TrimSpace(s))
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// FormatVulnReport renders a plain-text report suitable for saving.
func FormatVulnReport(res VulnResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CZHax network audit\nTarget: %s\nDate: %s\n", res.Target, time.Now().Format(time.RFC3339))
	if res.Command != "" {
		fmt.Fprintf(&b, "Command: %s\n", res.Command)
	}
	fmt.Fprintf(&b, "Hosts: %d up · audited %d", len(res.Hosts), res.Scanned)
	if res.Skipped > 0 {
		fmt.Fprintf(&b, " · skipped %d", res.Skipped)
	}
	b.WriteString("\n")
	if res.Canceled {
		b.WriteString("(scan stopped early)\n")
	}
	b.WriteString("\nHosts\n")
	for _, h := range res.Hosts {
		line := "  " + h.IP
		if h.Hostname != "" {
			line += " " + h.Hostname
		}
		if h.MAC != "" {
			line += " " + h.MAC
		}
		if len(h.Ports) > 0 {
			line += fmt.Sprintf(" (%d open)", len(h.Ports))
		}
		b.WriteString(line + "\n")
		for _, p := range h.Ports {
			fmt.Fprintf(&b, "    %s\n", p.Summary())
		}
	}
	b.WriteString("\nFindings\n")
	if len(res.Findings) == 0 {
		b.WriteString("  none\n")
	}
	for _, f := range res.Findings {
		fmt.Fprintf(&b, "  [%s] %s %s\n", f.Severity, f.Target(), f.Title)
		if f.Detail != "" {
			for _, line := range strings.Split(f.Detail, "\n") {
				fmt.Fprintf(&b, "      %s\n", strings.TrimSpace(line))
			}
		}
	}
	return b.String()
}

// FormatScanReport renders a plain-text report of a completed Local scan.
func FormatScanReport(res ScanResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CZHax local scan\nTarget: %s\nDate: %s\nMode: %s\n", res.Target, time.Now().Format(time.RFC3339), modeName(res.Mode))
	if res.Command != "" {
		fmt.Fprintf(&b, "Command: %s\n", res.Command)
	}
	if res.Canceled {
		b.WriteString("(scan stopped early)\n")
	}
	fmt.Fprintf(&b, "Hosts: %d up\n\n", len(res.Hosts))
	for _, h := range res.Hosts {
		line := h.IP
		if h.Hostname != "" {
			line += " " + h.Hostname
		}
		if h.MAC != "" {
			line += " " + h.MAC
		}
		if h.Vendor != "" {
			line += " (" + h.Vendor + ")"
		}
		b.WriteString(line + "\n")
		for _, p := range h.Ports {
			fmt.Fprintf(&b, "  %s\n", p.Summary())
		}
	}
	return b.String()
}

func modeName(m ScanMode) string {
	for _, o := range ScanOptions {
		if o.Mode == m {
			return o.Name
		}
	}
	return "Scan"
}
