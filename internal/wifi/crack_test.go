package wifi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltinWordlist(t *testing.T) {
	dir := t.TempDir()
	path, err := EnsureBuiltinWordlist(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 1500 {
		t.Fatalf("expected a useful list, got %d entries", len(lines))
	}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) < 8 || len(line) > 63 {
			t.Fatalf("invalid WPA candidate %q", line)
		}
	}
	// A second call reuses the file.
	again, err := EnsureBuiltinWordlist(dir)
	if err != nil || again != path {
		t.Fatalf("expected cached path, got %q %v", again, err)
	}
}

func TestListCapturesAndWordlists(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.pcap", "b.22000", "notes.txt", "c.PCAPNG"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	caps := ListCaptures(dir)
	if len(caps) != 3 {
		t.Fatalf("expected 3 captures, got %v", caps)
	}
	if err := os.WriteFile(filepath.Join(dir, "custom.txt"), []byte("password123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lists := ListWordlists(dir)
	found := false
	for _, name := range lists {
		if name == "custom.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("custom.txt missing from %v", lists)
	}
}

func TestCrackResultFormatting(t *testing.T) {
	if got := FormatCrackResult(CrackResult{Password: "hunter2"}); !strings.Contains(got, "hunter2") {
		t.Fatalf("unexpected success line %q", got)
	}
	if got := FormatCrackResult(CrackResult{}); !strings.Contains(got, "No key") {
		t.Fatalf("unexpected failure line %q", got)
	}
	if CrackAuto.String() != "Auto" || CrackHashcat.String() != "hashcat" || CrackAircrack.String() != "aircrack" {
		t.Fatal("engine labels changed")
	}
}

func TestCrackEngineSelectionRespectsRAM(t *testing.T) {
	if mb := TotalRAMMB(); mb <= 0 {
		t.Skip("/proc/meminfo unavailable")
	}
	if !HashcatViable() && DefaultCrackEngine() == CrackHashcat {
		t.Fatal("hashcat selected on a low-RAM host")
	}
}
