package config

import (
	"path/filepath"
	"testing"
)

func TestLoadSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "czhax", "config.json")

	cfg := Default()
	cfg.Viewport = ViewportCZ5314
	cfg.RefreshSeconds = 5

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got.Theme != "mono-hi" || got.Viewport != ViewportCZ5314 || got.RefreshSeconds != 5 {
		t.Fatalf("loaded config mismatch: %+v", got)
	}
}

func TestLoadMissingReturnsDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.json")
	got, err := Load(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Theme != "mono-hi" {
		t.Fatalf("expected default theme mono-hi, got %q", got.Theme)
	}
}

func TestSubGHzBandDefaultAndNormalize(t *testing.T) {
	cfg := Default()
	if cfg.SubGHzBand != "424" {
		t.Fatalf("default SubGHzBand = %q, want 424", cfg.SubGHzBand)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	cfg.SubGHzBand = "824"
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.SubGHzBand != "824" {
		t.Fatalf("loaded band = %q, want 824", got.SubGHzBand)
	}
	cfg.SubGHzBand = "nope"
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	got, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.SubGHzBand != "424" {
		t.Fatalf("invalid band normalized to %q, want 424", got.SubGHzBand)
	}
}

func TestNavWASDNormalize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := Default()
	cfg.NavMode = NavWASD
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.NavMode != NavWASD {
		t.Fatalf("NavMode = %q, want %q", got.NavMode, NavWASD)
	}
}
