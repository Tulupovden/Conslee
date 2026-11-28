package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadCreatesDefaultConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "config.yml")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.ListenAddr != ":8800" {
		t.Errorf("default listen addr = %q", cfg.Server.ListenAddr)
	}
	if cfg.IdleReaper.Interval != time.Minute {
		t.Errorf("default reaper interval = %v", cfg.IdleReaper.Interval)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("default config file was not created: %v", err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")

	cfg := &Config{
		Server:     ServerConfig{ListenAddr: ":9900"},
		IdleReaper: IdleReaperConfig{RawInterval: "30s", Interval: 30 * time.Second},
		Services: []ServiceConfig{
			{
				Name:           "wiki",
				Host:           "wiki.example.com",
				Containers:     []string{"wiki-app", "wiki-db"},
				TargetURL:      "http://127.0.0.1:8080",
				Mode:           "both",
				RawIdleTimeout: "10m",
				HealthPath:     "/health",
				SkipProxyCheck: true,
				Schedule:       &ScheduleConfig{Days: []string{"mon", "fri"}, Start: "08:00", Stop: "20:00"},
			},
			{
				Name:              "batch",
				Containers:        []string{"batch-worker"},
				Mode:              "schedule_only",
				RawIdleTimeout:    "0s",
				RawStartupTimeout: "1m",
			},
		},
	}

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if loaded.Server.ListenAddr != ":9900" {
		t.Errorf("listen addr = %q", loaded.Server.ListenAddr)
	}
	if len(loaded.Services) != 2 {
		t.Fatalf("services = %d, want 2", len(loaded.Services))
	}

	wiki := loaded.Services[0]
	if !wiki.SkipProxyCheck {
		t.Error("skip_proxy_check was not persisted")
	}
	if wiki.HealthPath != "/health" {
		t.Errorf("health_path = %q", wiki.HealthPath)
	}
	if wiki.IdleTimeout != 10*time.Minute {
		t.Errorf("idle timeout = %v", wiki.IdleTimeout)
	}
	if wiki.Schedule == nil || len(wiki.Schedule.Days) != 2 || wiki.Schedule.Start != "08:00" {
		t.Errorf("schedule lost: %+v", wiki.Schedule)
	}

	batch := loaded.Services[1]
	if batch.StartupTimeout != time.Minute {
		t.Errorf("startup timeout = %v", batch.StartupTimeout)
	}
	if batch.SkipProxyCheck {
		t.Error("skip_proxy_check must default to false")
	}
}

func TestLoadContainerNameCompatibility(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")

	legacy := []byte("server:\n  listen_addr: :8800\nservices:\n  - name: old\n    container_name: old-app\n")
	if err := os.WriteFile(path, legacy, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Services) != 1 {
		t.Fatalf("services = %d", len(cfg.Services))
	}
	if got := cfg.Services[0].Containers; len(got) != 1 || got[0] != "old-app" {
		t.Errorf("legacy container_name not migrated: %v", got)
	}
	if cfg.Services[0].StartupTimeout != 30*time.Second {
		t.Errorf("default startup timeout = %v", cfg.Services[0].StartupTimeout)
	}
}
