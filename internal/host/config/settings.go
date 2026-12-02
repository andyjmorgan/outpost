package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

const SettingsFile = "config.json"

func readSettings(dir string) (map[string]json.RawMessage, error) {
	data, err := os.ReadFile(filepath.Join(dir, SettingsFile))
	settings := make(map[string]json.RawMessage)
	if errors.Is(err, fs.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, fmt.Errorf("%s: %w", SettingsFile, err)
	}
	if settings == nil {
		return nil, fmt.Errorf("%s must contain a JSON object", SettingsFile)
	}
	return settings, nil
}

// WireLog returns the local override, or the startup setting if it is absent.
func WireLog(dir string, fallback bool) (bool, error) {
	settings, err := readSettings(dir)
	if err != nil {
		return false, err
	}
	switch string(settings["wireLog"]) {
	case "":
		return fallback, nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("%s: wireLog must be true or false", SettingsFile)
	}
}

func SetWireLog(dir string, enabled bool) error {
	settings, err := readSettings(dir)
	if err != nil {
		return err
	}
	settings["wireLog"] = json.RawMessage(strconv.FormatBool(enabled))
	return writeJSON(filepath.Join(dir, SettingsFile), settings)
}
