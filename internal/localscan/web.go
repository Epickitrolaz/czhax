package localscan

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// WebPorts are the usual appliance/admin listeners checked by the service
// probe. Only these ports are tried, so a /24 sweep stays quick on a CM0.
var WebPorts = []int{80, 443, 8080, 8443, 8000, 8888}

// WebPaths are the default installation/admin paths probed on every web
// service. A 401/403 still counts as present because it usually means a login
// page or protected console is installed.
var WebPaths = []string{
	"/",
	"/admin",
	"/login",
	"/setup",
	"/cgi-bin/luci",
	"/phpmyadmin/",
	"/manager/html",
	"/wp-login.php",
	"/server-status",
	"/robots.txt",
	"/.well-known/security.txt",
}

// WebProbeConfig configures the common-service and default-path probe.
type WebProbeConfig struct {
	Target   string
	Hosts    []string
	Timeout  time.Duration
	MaxHosts int
}

// WebPath is one discovered default path on a service.
type WebPath struct {
	Path   string
	Status int
	Title  string
}

// WebService is one HTTP(S) listener found on a host.
type WebService struct {
	Host   string
	Port   int
	Scheme string
	Status int
	Title  string
	Server string
	Auth   string
	Paths  []WebPath
}

// Addr returns host:port.
func (s WebService) Addr() string { return net.JoinHostPort(s.Host, strconv.Itoa(s.Port)) }

// Line is the compact list row detail.
func (s WebService) Line() string {
	var parts []string
	if s.Title != "" {
		parts = append(parts, s.Title)
	}
	if s.Server != "" {
		parts = append(parts, s.Server)
	}
	if len(s.Paths) > 0 {
		parts = append(parts, fmt.Sprintf("%d paths", len(s.Paths)))
	}
	if len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("HTTP %d", s.Status))
	}
	return strings.Join(parts, " · ")
}

// WebProgress streams per-host progress and partial results.
type WebProgress struct {
	Done     int
	Total    int
	Line     string
	Services []WebService
}

// WebResult is the complete probe result.
type WebResult struct {
	Target   string
	Services []WebService
	Hosts    []string
	Canceled bool
	Probed   int
}

// RunWebProbe checks common HTTP ports and default paths on the supplied hosts
// (or discovers live hosts when only a subnet is given).
func RunWebProbe(ctx context.Context, cfg WebProbeConfig, onProgress func(WebProgress)) (WebResult, error) {
	target := strings.TrimSpace(cfg.Target)
	res := WebResult{Target: target}
	emit := func(p WebProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}

	hosts := append([]string(nil), cfg.Hosts...)
	if net.ParseIP(target) != nil {
		hosts = []string{target}
	}
	if len(hosts) == 0 {
		if ip := net.ParseIP(target); ip != nil {
			hosts = []string{target}
		} else if target != "" {
			if FindNmap() != "" {
				emit(WebProgress{Line: "Discovering live hosts…"})
				disc, err := RunScan(ctx, ScanRequest{Target: target, Mode: ScanDiscovery}, func(p ScanProgress) {
					emit(WebProgress{Line: p.Line})
				})
				if err != nil && ctx.Err() == nil {
					return res, err
				}
				if ctx.Err() != nil {
					res.Canceled = true
					return res, ctx.Err()
				}
				for _, h := range disc.Hosts {
					hosts = append(hosts, h.IP)
				}
			} else {
				return res, errors.New("nmap needed to discover hosts (or scan first)")
			}
		}
	}
	if len(hosts) == 0 {
		return res, nil
	}
	maxHosts := cfg.MaxHosts
	if maxHosts <= 0 || maxHosts > maxVulnHosts {
		maxHosts = maxVulnHosts
	}
	if len(hosts) > maxHosts {
		hosts = hosts[:maxHosts]
	}
	res.Hosts = hosts
	res.Probed = len(hosts)

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
			DisableKeepAlives:   true,
			MaxIdleConnsPerHost: 1,
			DialContext:         (&net.Dialer{Timeout: timeout}).DialContext,
		},
	}

	type job struct {
		host string
		port int
	}
	jobs := make(chan job)
	results := make(chan WebService)
	var wg sync.WaitGroup
	workers := 6
	if len(hosts)*len(WebPorts) < workers {
		workers = max(1, len(hosts)*len(WebPorts))
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				if ctx.Err() != nil {
					return
				}
				if svc, ok := probeWebService(ctx, client, j.host, j.port, timeout); ok {
					select {
					case results <- svc:
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, h := range hosts {
			for _, p := range WebPorts {
				select {
				case jobs <- job{host: h, port: p}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(results)
		close(done)
	}()

	probed := 0
	total := len(hosts)
	for svc := range results {
		res.Services = append(res.Services, svc)
		probed++
		emit(WebProgress{Done: probed, Total: total, Line: svc.Host + " · " + svc.Line(), Services: append([]WebService(nil), res.Services...)})
	}
	<-done
	if ctx.Err() != nil {
		res.Canceled = true
		return res, ctx.Err()
	}
	sort.Slice(res.Services, func(i, j int) bool {
		if res.Services[i].Host != res.Services[j].Host {
			return res.Services[i].Host < res.Services[j].Host
		}
		return res.Services[i].Port < res.Services[j].Port
	})
	emit(WebProgress{Done: total, Total: total, Line: fmt.Sprintf("%d web services", len(res.Services)), Services: res.Services})
	return res, nil
}

func probeWebService(ctx context.Context, client *http.Client, host string, port int, timeout time.Duration) (WebService, bool) {
	scheme := "http"
	if port == 443 || port == 8443 {
		scheme = "https"
	}
	svc := WebService{Host: host, Port: port, Scheme: scheme}
	status, title, server, auth, location, ok := fetchWeb(ctx, client, fmt.Sprintf("%s://%s/", scheme, net.JoinHostPort(host, strconv.Itoa(port))), timeout)
	if !ok {
		// Some appliances redirect HTTP→HTTPS on the same port; retry the other scheme once.
		other := "http"
		if scheme == "http" {
			other = "https"
		}
		status, title, server, auth, location, ok = fetchWeb(ctx, client, fmt.Sprintf("%s://%s/", other, net.JoinHostPort(host, strconv.Itoa(port))), timeout)
		if !ok {
			return WebService{}, false
		}
		svc.Scheme = other
	}
	svc.Status, svc.Title, svc.Server, svc.Auth = status, title, server, auth
	if location != "" && svc.Title == "" {
		svc.Title = "→ " + location
	}
	follow := *client
	follow.CheckRedirect = nil // follow up to the stdlib limit for path checks
	for _, path := range WebPaths {
		if ctx.Err() != nil {
			return svc, true
		}
		url := fmt.Sprintf("%s://%s%s", svc.Scheme, net.JoinHostPort(host, strconv.Itoa(port)), path)
		st, ti, _, _, _, finalPath, pok := fetchWebFollow(ctx, &follow, url, timeout)
		if !pok || !pathPresent(st) {
			continue
		}
		if path == "/" {
			continue // root already represented by the service row
		}
		if finalPath == "/" {
			continue // generic redirect to the site root: the path is not installed
		}
		svc.Paths = append(svc.Paths, WebPath{Path: path, Status: st, Title: ti})
	}
	return svc, true
}

// pathPresent treats auth-gated responses as installed paths.
func pathPresent(status int) bool {
	switch {
	case status >= 200 && status < 400:
		return true
	case status == 401, status == 403, status == 405:
		return true
	}
	return false
}

var titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

func fetchWeb(ctx context.Context, client *http.Client, url string, timeout time.Duration) (status int, title, server, auth, location string, ok bool) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", "", "", "", false
	}
	req.Header.Set("User-Agent", "CZHax/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", "", "", "", false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if m := titleRe.FindStringSubmatch(string(body)); len(m) > 1 {
		title = collapseSpace(stripTags(m[1]))
	}
	server = strings.TrimSpace(resp.Header.Get("Server"))
	auth = strings.TrimSpace(resp.Header.Get("WWW-Authenticate"))
	location = strings.TrimSpace(resp.Header.Get("Location"))
	return resp.StatusCode, title, server, auth, location, true
}

// fetchWebFollow follows redirects and also reports the final URL path so a
// root redirect is not mistaken for an installed admin path.
func fetchWebFollow(ctx context.Context, client *http.Client, url string, timeout time.Duration) (status int, title, server, auth, location, finalPath string, ok bool) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", "", "", "", "", false
	}
	req.Header.Set("User-Agent", "CZHax/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", "", "", "", "", false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if m := titleRe.FindStringSubmatch(string(body)); len(m) > 1 {
		title = collapseSpace(stripTags(m[1]))
	}
	server = strings.TrimSpace(resp.Header.Get("Server"))
	auth = strings.TrimSpace(resp.Header.Get("WWW-Authenticate"))
	location = strings.TrimSpace(resp.Header.Get("Location"))
	finalPath = "/"
	if resp.Request != nil && resp.Request.URL != nil {
		finalPath = resp.Request.URL.Path
	}
	return resp.StatusCode, title, server, auth, location, finalPath, true
}

func stripTags(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		switch r {
		case '<':
			in = true
		case '>':
			in = false
		default:
			if !in {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// FormatWebReport renders the probe result as plain text.
func FormatWebReport(res WebResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CZHax web service probe\nTarget: %s\nDate: %s\nHosts: %d\n\n", res.Target, time.Now().Format(time.RFC3339), res.Probed)
	if res.Canceled {
		b.WriteString("(probe stopped early)\n\n")
	}
	if len(res.Services) == 0 {
		b.WriteString("No HTTP services found\n")
		return b.String()
	}
	for _, s := range res.Services {
		fmt.Fprintf(&b, "%s://%s  HTTP %d\n", s.Scheme, s.Addr(), s.Status)
		if s.Title != "" {
			fmt.Fprintf(&b, "  Title:  %s\n", s.Title)
		}
		if s.Server != "" {
			fmt.Fprintf(&b, "  Server: %s\n", s.Server)
		}
		if s.Auth != "" {
			fmt.Fprintf(&b, "  Auth:   %s\n", s.Auth)
		}
		for _, p := range s.Paths {
			fmt.Fprintf(&b, "  %-28s %d %s\n", p.Path, p.Status, p.Title)
		}
		b.WriteString("\n")
	}
	return b.String()
}
