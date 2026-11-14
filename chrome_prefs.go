package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// chromeTranslatePreference reads the last-used Chrome profile (read-only) and
// reports whether Chrome's built-in page translation is enabled. The app does
// not modify browser preferences; it only uses this to show an actionable hint.
func chromeTranslatePreference() (known bool, enabled bool, path string) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		if cache, err := os.UserCacheDir(); err == nil {
			base = cache
		}
	}
	if base == "" {
		return false, false, ""
	}
	candidates := []string{
		filepath.Join(base, "Google", "Chrome", "User Data"),
		filepath.Join(base, "Google", "Chrome Beta", "User Data"),
		filepath.Join(base, "Chromium", "User Data"),
	}
	for _, userData := range candidates {
		localState, err := os.ReadFile(filepath.Join(userData, "Local State"))
		if err != nil {
			continue
		}
		var state struct {
			Profile struct {
				LastUsed string `json:"last_used"`
			} `json:"profile"`
		}
		if json.Unmarshal(localState, &state) != nil {
			continue
		}
		profile := state.Profile.LastUsed
		if profile == "" {
			profile = "Default"
		}
		prefPath := filepath.Join(userData, profile, "Preferences")
		data, err := os.ReadFile(prefPath)
		if err != nil {
			continue
		}
		var prefs struct {
			Translate struct {
				Enabled *bool `json:"enabled"`
			} `json:"translate"`
		}
		if json.Unmarshal(data, &prefs) != nil || prefs.Translate.Enabled == nil {
			return false, false, prefPath
		}
		return true, *prefs.Translate.Enabled, prefPath
	}
	return false, false, ""
}

func chromeTranslateDisabled() bool {
	known, enabled, _ := chromeTranslatePreference()
	return known && !enabled
}
