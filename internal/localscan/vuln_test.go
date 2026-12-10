package localscan

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseVulnXMLFindings(t *testing.T) {
	raw := []byte(`<?xml version="1.0"?>
<nmaprun scanner="nmap">
  <host>
    <status state="up" reason="arp-response"/>
    <address addr="192.168.1.10" addrtype="ipv4"/>
    <ports>
      <port protocol="tcp" portid="80">
        <state state="open"/>
        <service name="http" product="nginx" version="1.24"/>
        <script id="http-title" output="Router admin"/>
        <script id="http-enum" output="&#xa;|  /admin/: Admin login&#xa;|  /setup: Setup wizard"/>
        <script id="http-headers" output="&#xa;| Server: nginx/1.24"/>
      </port>
      <port protocol="tcp" portid="443">
        <state state="open"/>
        <service name="https" product="nginx"/>
        <script id="ssl-ccs-injection" output="&#xa;  VULNERABLE: CCS injection"/>
      </port>
    </ports>
    <hostscript>
      <script id="vulners" output="&#xa;|   CVE-2023-1234   9.8   https://example.test/&#xa;|   CVE-2022-0001   4.3   https://example.test/"/>
    </hostscript>
  </host>
</nmaprun>`)
	hosts, findings, err := ParseVulnXML(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0].IP != "192.168.1.10" || len(hosts[0].Ports) != 2 {
		t.Fatalf("unexpected hosts: %+v", hosts)
	}
	var titles []string
	for _, f := range findings {
		titles = append(titles, f.Title)
	}
	joined := strings.Join(titles, "|")
	for _, want := range []string{"CVE-2023-1234", "CVE-2022-0001", "HTTP title", "Path /admin/", "Path /setup", "HTTP headers", "Ssl ccs injection"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in findings %q", want, joined)
		}
	}
	if findings[0].Severity != "HIGH" || findings[0].Host != "192.168.1.10" {
		t.Fatalf("unexpected first finding %+v", findings[0])
	}
}

func TestNmapScriptArgs(t *testing.T) {
	args := strings.Join(nmapScriptArgs(false, []string{"192.168.1.0/24"}, 30e9), " ")
	for _, want := range []string{"--script vuln,http-title,http-enum,http-headers", "--script-timeout 30s", "--top-ports 200", "-Pn", "192.168.1.0/24"} {
		if !strings.Contains(args, want) {
			t.Fatalf("missing %q in %q", want, args)
		}
	}
}

func TestFetchWebAndPaths(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Server", "czhax-test")
			_, _ = w.Write([]byte("<html><head><title> Test &amp; Router </title></head></html>"))
		case "/admin":
			w.WriteHeader(http.StatusUnauthorized)
			w.Header().Set("WWW-Authenticate", `Basic realm="router"`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	client := srv.Client()
	status, title, server, _, _, ok := fetchWeb(context.Background(), client, srv.URL+"/", 2e9)
	if !ok || status != 200 || !strings.Contains(title, "Test") || server != "czhax-test" {
		t.Fatalf("unexpected root fetch: %d %q %q ok=%v", status, title, server, ok)
	}
	if !pathPresent(status) || !pathPresent(401) || !pathPresent(403) || pathPresent(404) {
		t.Fatal("pathPresent classification is wrong")
	}
	// A redirect to the site root must be reported as the root path so the
	// probe does not list every guessed path as installed.
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin" {
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("<title>root</title>"))
	}))
	defer redirect.Close()
	st, _, _, _, _, finalPath, ok := fetchWebFollow(context.Background(), redirect.Client(), redirect.URL+"/admin", 2e9)
	if !ok || st != 200 || finalPath != "/" {
		t.Fatalf("unexpected redirect follow: status=%d path=%q ok=%v", st, finalPath, ok)
	}
}

func TestFormatReports(t *testing.T) {
	scan := ScanResult{Target: "192.168.1.0/24", Mode: ScanService, Hosts: []Host{{
		IP: "192.168.1.2", Hostname: "gw", Ports: []Port{{Number: 80, Protocol: "tcp", Service: "http"}},
	}}}
	if out := FormatScanReport(scan); !strings.Contains(out, "192.168.1.2") || !strings.Contains(out, "80/tcp http") {
		t.Fatalf("unexpected scan report %q", out)
	}
	vuln := VulnResult{Target: "192.168.1.0/24", Findings: []VulnFinding{{
		Host: "192.168.1.2", Port: 80, Severity: "HIGH", Title: "CVE-2023-1234", Detail: "vulnerable",
	}}}
	if out := FormatVulnReport(vuln); !strings.Contains(out, "[HIGH]") || !strings.Contains(out, "CVE-2023-1234") {
		t.Fatalf("unexpected vuln report %q", out)
	}
	web := WebResult{Target: "192.168.1.0/24", Services: []WebService{{
		Host: "192.168.1.2", Port: 80, Scheme: "http", Status: 200, Title: "Router",
		Paths: []WebPath{{Path: "/admin", Status: 401}},
	}}}
	if out := FormatWebReport(web); !strings.Contains(out, "http://192.168.1.2:80") || !strings.Contains(out, "/admin") {
		t.Fatalf("unexpected web report %q", out)
	}
}
