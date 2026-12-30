package main

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

func TestImportPatch(t *testing.T) {
	current := model.AppConfig{SongsDir: "/old", RecordsPerPage: 25, ShowTips: true}
	patch, err := importPatch([]byte(`{
		"songsDir": "/new",
		"recordsPerPage": "50",
		"showTips": false,
		"windowState": {"x": 1},
		"unknown": 1,
		"hotkeys": {"toggleOverlay": 5},
		"extraFolders": {},
		"uiScale": 1.5
	}`), current)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(patch, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"songsDir": "/new", "showTips": false, "uiScale": 1.5}
	if len(got) != len(want) {
		t.Fatalf("patch = %s", patch)
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("patch[%q] = %v, want %v", key, got[key], value)
		}
	}

	for _, data := range []string{`[]`, `null`, `{}`, `{"songsDir": 1}`, `not json`} {
		if _, err := importPatch([]byte(data), current); err == nil {
			t.Errorf("importPatch(%q) succeeded", data)
		}
	}
}

func TestExportLeavesTheWindowOut(t *testing.T) {
	data, err := exportSettings(model.AppConfig{SongsDir: "/songs", WindowState: &model.WindowState{Width: 10}})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["windowState"]; ok || got["songsDir"] != "/songs" {
		t.Errorf("backup = %s", data)
	}
}

func TestDirSizeCountsLinkedBlobsOnce(t *testing.T) {
	dir := t.TempDir()
	body := filepath.Join(dir, "body")
	if err := os.WriteFile(body, make([]byte, 100), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(body, filepath.Join(dir, "record-blob")); err != nil {
		t.Fatal(err)
	}
	if size, err := dirSize(dir); err != nil || size != 100 {
		t.Errorf("dirSize = %d, %v, want 100", size, err)
	}
	if size, err := dirSize(filepath.Join(dir, "missing")); err != nil || size != 0 {
		t.Errorf("dirSize of a missing folder = %d, %v, want 0", size, err)
	}
}
