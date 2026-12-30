package main

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/auron-labs/mygo"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/desktop"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/library"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

// Settings reads and changes the settings, with the file dialogs that fill
// them.
type Settings struct {
	config  *config.Store
	library *library.Library
	desktop *desktop.Desktop
}

// Get returns the settings.
func (s *Settings) Get() model.AppConfig { return s.config.Get() }

// Set changes the settings present in patch.
func (s *Settings) Set(patch jsontext.Value) (model.AppConfig, error) {
	previous := s.config.Get()
	next, err := s.config.Set(patch)
	s.apply(previous, next)
	return next, err
}

// apply puts changed settings into effect.
func (s *Settings) apply(previous, next model.AppConfig) {
	s.desktop.RegisterHotkeys()
	s.desktop.SetUIScale(next.UIScale)
	// Another library: what was cached about the old one would point into the
	// wrong folder.
	if next.SongsDir != previous.SongsDir {
		s.library.Invalidate()
	}
}

// SongsDirExists reports whether the Songs folder is there.
func (s *Settings) SongsDirExists() bool {
	_, err := os.Stat(s.config.Get().SongsDir)
	return err == nil
}

// SetUIScale zooms the page without saving the value.
func (s *Settings) SetUIScale(scale float64) { s.desktop.SetUIScale(scale) }

// ChooseDirectory asks for a folder, starting at defaultPath if that exists. It
// returns null if the user cancels.
func (s *Settings) ChooseDirectory(ctx context.Context, defaultPath string) (*string, error) {
	options := mygo.OpenDialogOptions{Directory: true}
	if _, err := os.Stat(defaultPath); err == nil {
		options.DefaultPath = defaultPath
	}
	return choose(ctx, options)
}

// ChooseSongFile asks for a chart file to install, or returns null.
func (s *Settings) ChooseSongFile(ctx context.Context) (*model.ChosenFile, error) {
	path, err := choose(ctx, mygo.OpenDialogOptions{
		Title: "Select a chart file to install",
		Filters: []mygo.FileFilter{
			{Name: "Charts & archives", Extensions: []string{"zip", "rar", "7z", "sng", "rb3con", "con"}},
			{Name: "All files", Extensions: []string{"*"}},
		},
	})
	if path == nil {
		return nil, err
	}
	name := (*path)[strings.LastIndexAny(*path, `\/`)+1:]
	if name == "" {
		name = *path
	}
	return &model.ChosenFile{Path: *path, Name: name}, nil
}

// ChooseExe asks for the Clone Hero executable, or returns null.
func (s *Settings) ChooseExe(ctx context.Context) (*string, error) {
	allFiles := mygo.FileFilter{Name: "All files", Extensions: []string{"*"}}
	var options mygo.OpenDialogOptions
	switch runtime.GOOS {
	case "darwin":
		options.Title = "Select Clone Hero.app"
		options.Filters = []mygo.FileFilter{{Name: "Application", Extensions: []string{"app"}}, allFiles}
	case "linux":
		// The Linux binary has no extension to filter by.
		options.Title = "Select CloneHero.x86_64 (or launcher script)"
		options.Filters = []mygo.FileFilter{allFiles}
	default:
		options.Title = "Select Clone Hero.exe"
		options.Filters = []mygo.FileFilter{{Name: "Executable", Extensions: []string{"exe"}}, allFiles}
	}
	return choose(ctx, options)
}

// choose shows an open dialog over the calling window.
func choose(ctx context.Context, options mygo.OpenDialogOptions) (*string, error) {
	options.Parent = mygo.CallerWindow(ctx)
	paths, err := mygo.Dialog.Open(options)
	if err != nil || len(paths) == 0 {
		return nil, err
	}
	return &paths[0], nil
}

var settingsFilters = []mygo.FileFilter{{Name: "Settings", Extensions: []string{"json"}}}

// Export backs the settings up to a file the user chooses. It reports false if
// the user cancels.
func (s *Settings) Export(ctx context.Context) (bool, error) {
	name := "chart-studio-settings.json"
	if documents, err := mygo.App.Path(mygo.PathDocuments); err == nil {
		name = filepath.Join(documents, name)
	}
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      mygo.CallerWindow(ctx),
		Title:       "Back up settings",
		DefaultPath: name,
		Filters:     settingsFilters,
	})
	if err != nil || path == "" {
		return false, err
	}
	data, err := exportSettings(s.config.Get())
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return false, fmt.Errorf("back up settings: %w", err)
	}
	return true, nil
}

// exportSettings is the backup of c. The window geometry belongs to this
// computer and stays out.
func exportSettings(c model.AppConfig) ([]byte, error) {
	c.WindowState = nil
	backup := struct {
		model.AppConfig
		WindowState *model.WindowState `json:"windowState,omitzero"`
	}{AppConfig: c}
	return json.Marshal(backup, jsontext.WithIndent("  "), jsontext.AllowInvalidUTF8(true))
}

var errNotBackup = errors.New("That file is not a Chart Studio settings backup.")

// Import restores a backup the user chooses. It returns null if the user
// cancels.
func (s *Settings) Import(ctx context.Context) (*model.AppConfig, error) {
	path, err := choose(ctx, mygo.OpenDialogOptions{Title: "Restore settings", Filters: settingsFilters})
	if path == nil {
		return nil, err
	}
	data, err := os.ReadFile(*path)
	if err != nil {
		slog.Warn("read settings backup", "path", *path, "error", err)
		return nil, errNotBackup
	}
	previous := s.config.Get()
	patch, err := importPatch(data, previous)
	if err != nil {
		slog.Warn("read settings backup", "path", *path, "error", err)
		return nil, errNotBackup
	}
	next, err := s.config.Set(patch)
	s.apply(previous, next)
	if err != nil {
		return nil, err
	}
	return &next, nil
}

// importPatch takes from a backup the settings that are known and have the
// type of the current value.
func importPatch(data []byte, current model.AppConfig) (jsontext.Value, error) {
	lenient := json.JoinOptions(jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true))
	var backup, known map[string]jsontext.Value
	if err := json.Unmarshal(data, &backup, lenient); err != nil {
		return nil, err
	}
	if backup["songsDir"].Kind() != '"' {
		return nil, errors.New("no songsDir")
	}
	encoded, err := json.Marshal(current, lenient)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(encoded, &known, lenient); err != nil {
		return nil, err
	}
	patch := map[string]jsontext.Value{}
	for key, value := range backup {
		now, ok := known[key]
		if key == "windowState" || !ok {
			continue
		}
		// An unset object may be restored from null or a string.
		unset := now.Kind() == 'n' && (value.Kind() == 'n' || value.Kind() == '"')
		if !unset && jsonType(value) != jsonType(now) {
			continue
		}
		// A value that does not fit its setting would reject the whole backup.
		single, err := json.Marshal(map[string]jsontext.Value{key: value}, lenient)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(single, new(model.AppConfig), lenient); err != nil {
			slog.Warn("skipped invalid setting of a backup", "key", key, "error", err)
			continue
		}
		patch[key] = value
	}
	return json.Marshal(patch, lenient)
}

// jsonType folds the kinds of a JSON value into string, number, boolean and
// object.
func jsonType(v jsontext.Value) jsontext.Kind {
	switch k := v.Kind(); k {
	case 'f':
		return 't'
	case 'n', '[':
		return '{'
	default:
		return k
	}
}

// Reset restores the default settings once the user confirms. It returns null
// if the user cancels.
func (s *Settings) Reset(ctx context.Context) (*model.AppConfig, error) {
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent:        mygo.CallerWindow(ctx),
		Type:          mygo.MessageWarning,
		Title:         "Reset all settings",
		Message:       "Reset all settings to their defaults?",
		Detail:        "Every setting goes back to its default. Only your folder and game paths stay as they are.",
		Buttons:       []string{"Reset settings", "Cancel"},
		DefaultButton: 1,
		CancelButton:  1,
	})
	if err != nil || result.Button != 0 {
		return nil, err
	}
	previous := s.config.Get()
	next, err := s.config.Reset()
	s.apply(previous, next)
	if err != nil {
		return nil, err
	}
	return &next, nil
}
