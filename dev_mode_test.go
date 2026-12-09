package kvm

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSetDevModeStateReturnsWhileSSHDaemonRuns(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nsleep 10 &\n"
	if err := os.WriteFile(filepath.Join(dir, "dropbear.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	saved := devModeFile
	devModeFile = filepath.Join(dir, "jetkvm", "devmode.enable")
	t.Cleanup(func() { devModeFile = saved })

	done := make(chan error, 1)
	go func() { done <- rpcSetDevModeState(true) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("rpcSetDevModeState(true) = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("rpcSetDevModeState(true) did not return within 2 s while the started daemon runs")
	}

	if _, err := os.Stat(devModeFile); err != nil {
		t.Fatalf("dev mode file after enable: %v", err)
	}
}
