package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/czhax/czhax/internal/localscan"
)

func TestLocalAuditTabBoundsAndStates(t *testing.T) {
	sizes := []struct {
		name string
		w, h int
	}{
		{"CZ_40x10", 40, 10},
		{"CZ_45x10", 45, 10},
		{"CZ_53x14", 53, 14},
		{"Wide_100x30", 100, 30},
	}
	for _, sz := range sizes {
		m := newLocalTestModel(t, sz.w, sz.h)
		m.Local.SyncInterfaces(sampleLocalIfaces())
		m.Local.SelectedIface = sampleLocalIfaces()[0]
		m.Local.Result.Hosts = []localscan.Host{{IP: "10.0.0.2", Hostname: "gw"}}
		m.ActiveTabs[ViewLocal] = LocalTabAudit
		m.LocalAudit.NmapPath = "/usr/bin/nmap"
		m.syncAuditTarget()

		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Local/Audit/Setup")

		// Cycle audit kind.
		m = sendKey(m, "right")
		if m.LocalAudit.Kind != auditKindWeb {
			t.Fatalf("[%s] expected web probe kind, got %v", sz.name, m.LocalAudit.Kind)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Local/Audit/WebSetup")

		// Running with streamed lines.
		m.LocalAudit.Kind = auditKindVuln
		m.LocalAudit.Mode = auditModeRunning
		m.LocalAudit.Running = true
		m.LocalAudit.Started = time.Now().Add(-2 * time.Second)
		m.LocalAudit.Phase = "scan"
		m.LocalAudit.ApplyVulnProgress(m.LocalAudit.Seq, localscan.VulnProgress{Line: "NSE: checking 10.0.0.2"})
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Local/Audit/Running")

		// Results list and detail.
		m.LocalAudit.Running = false
		m.LocalAudit.Mode = auditModeResults
		m.LocalAudit.Findings = []localscan.VulnFinding{{
			Host: "10.0.0.2", Port: 80, Protocol: "tcp", Service: "http",
			Script: "http-vuln-cve2021-41773", Severity: "HIGH",
			Title: "CVE-2021-41773", Detail: "VULNERABLE: path traversal",
		}}
		m.LocalAudit.ItemCursor = 0
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Local/Audit/Results")

		m.LocalAudit.Mode = auditModeDetail
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Local/Audit/Detail")

		// Save prompt for the report.
		m = sendKey(m, "w")
		if !m.Save.Active || !strings.Contains(m.Save.Title, "Audit") {
			t.Fatalf("[%s] expected audit save prompt, got %+v", sz.name, m.Save)
		}
	}

	// Web detail rendering.
	m := newLocalTestModel(t, 53, 14)
	m.Local.SyncInterfaces(sampleLocalIfaces())
	m.Local.SelectedIface = sampleLocalIfaces()[0]
	m.ActiveTabs[ViewLocal] = LocalTabAudit
	m.LocalAudit.Kind = auditKindWeb
	m.LocalAudit.Mode = auditModeDetail
	m.LocalAudit.Services = []localscan.WebService{{
		Host: "10.0.0.2", Port: 80, Scheme: "http", Status: 200, Title: "Router",
		Server: "lighttpd", Paths: []localscan.WebPath{{Path: "/admin", Status: 401, Title: "Login"}},
	}}
	assertFitsBounds(t, m.View(), 53, 14, "Local/Audit/WebDetail")
}
