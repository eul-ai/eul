package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/eul-ai/eul/atomicfile"
)

// preferences are the choices from the setup. Models has the model for each
// provider.
type preferences struct {
	Provider string            `json:"provider"`
	Models   map[string]string `json:"models"`
}

func preferencesPath(home string) string {
	return filepath.Join(home, "config.json")
}

func loadPreferences(home string) (preferences, error) {
	saved := preferences{Models: make(map[string]string)}
	encoded, err := os.ReadFile(preferencesPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return saved, nil
	}
	if err != nil {
		return preferences{}, fmt.Errorf("read configuration: %w", err)
	}

	if err := json.Unmarshal(encoded, &saved); err != nil {
		return preferences{}, fmt.Errorf("read configuration %s: %w", preferencesPath(home), err)
	}
	return saved, nil
}

func (saved preferences) save(home string) error {
	encoded, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return fmt.Errorf("save configuration: %w", err)
	}

	if err := os.MkdirAll(home, 0o700); err != nil {
		return fmt.Errorf("save configuration: %w", err)
	}
	if err := atomicfile.Write(preferencesPath(home), append(encoded, '\n'), 0o600); err != nil {
		return fmt.Errorf("save configuration: %w", err)
	}
	return nil
}
