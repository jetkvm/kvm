package kvm

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestSerialSettingsBeforeFirstSave(t *testing.T) {
	useFakeExtensionPort(t)
	path := filepath.Join(t.TempDir(), "serialSettings.json")
	settings, err := getSerialSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if settings.BaudRate != 115200 || settings.DataBits != 8 || settings.Parity != "none" || settings.StopBits != "1" {
		t.Fatalf("expected 115200 baud 8N1, got %+v", settings)
	}
	if settings.Buttons == nil || len(settings.Buttons) != 0 {
		t.Fatalf("expected an empty quick command list, got %#v", settings.Buttons)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no settings file before the first save, stat returned %v", err)
	}
}

func TestSerialSettingsReportsOpenError(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(parent, nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := getSerialSettings(filepath.Join(parent, "serialSettings.json"))
	if !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("expected ENOTDIR, got %v", err)
	}
}

func TestSerialSettingsRejectsTruncatedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "serialSettings.json")
	if err := os.WriteFile(path, []byte(`{"baudRate":9600,`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := getSerialSettings(path); err == nil {
		t.Fatal("expected an error for incomplete settings")
	}
}

func TestSerialSettingsAfterFileRemoval(t *testing.T) {
	useFakeExtensionPort(t)

	path := filepath.Join(t.TempDir(), "serialSettings.json")
	data := []byte(`{"baudRate":9600,"dataBits":7,"parity":"even","stopBits":"2","buttons":[{"label":"Status","command":"uptime"}]}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	saved, err := getSerialSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if extPort.settings.mode.BaudRate != 9600 || saved.BaudRate != 9600 || len(saved.Buttons) != 1 || saved.Buttons[0].Command != "uptime" {
		t.Fatalf("failed to load saved settings: %+v", saved)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	settings, err := getSerialSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if settings.BaudRate != 115200 || settings.Buttons == nil || len(settings.Buttons) != 0 {
		t.Fatalf("expected defaults without saved commands after file removal, got %+v", settings)
	}
	if extPort.settings.mode.BaudRate != 115200 {
		t.Fatalf("console still uses %d baud after file removal", extPort.settings.mode.BaudRate)
	}
}
