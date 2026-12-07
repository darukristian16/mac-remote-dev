package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/darukristian16/mac-remote-dev/internal/server"
)

func TestStateDirMustBePersistent(t *testing.T) {
	home, _ := os.UserHomeDir()
	for _, bad := range []string{"", os.TempDir(), filepath.Join(os.TempDir(), "console"), "/tmp/console", "/private/tmp/x"} {
		if err := checkStateDir(bad); err == nil {
			t.Errorf("checkStateDir(%q) accepted a missing or temporary folder", bad)
		}
	}
	if err := checkStateDir(filepath.Join(home, "Library/Application Support/Console/tsnet")); err != nil {
		t.Errorf("persistent folder refused: %v", err)
	}
}

func TestDevModeRefusesNonLoopback(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:0", ":0", "100.64.0.1:0", "example.com:0"} {
		if err := runDev(context.Background(), server.Config{}, addr, "laptop"); err == nil {
			t.Errorf("runDev(%q) did not refuse", addr)
		}
	}
	if err := runDev(context.Background(), server.Config{}, "127.0.0.1:0", ""); err == nil {
		t.Error("runDev without a device did not refuse")
	}
}
