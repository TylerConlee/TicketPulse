package services

import (
	"encoding/json"
	"fmt"
	"strings"
)

// SettingsDocument describes one feature's settings, stored as a JSON document
// under Key in the configuration table. Every feature that adds settings
// registers a document here, so settings export and import (roadmap 8c) can
// list, validate and apply them without knowing each feature.
type SettingsDocument struct {
	Key   string
	Title string
	// Version is the current schema version. Stored documents carry the
	// version they were written with ("version"; missing means 1), and
	// Normalize upgrades older ones.
	Version int
	// Normalize parses a stored or imported document, upgrades it to Version,
	// fills defaults and validates it, and returns the canonical JSON to store.
	Normalize func(raw string) (string, error)
}

var settingsDocuments = []SettingsDocument{
	{
		Key:     CfgCSSettings,
		Title:   "Customer Success",
		Version: csSettingsVersion,
		Normalize: func(raw string) (string, error) {
			if err := checkSettingsVersion(raw, csSettingsVersion); err != nil {
				return "", err
			}
			s := DefaultCustomerSuccessSettings()
			if err := json.Unmarshal([]byte(raw), &s); err != nil {
				return "", fmt.Errorf("customer success settings: %w", err)
			}
			return s.JSON(), nil
		},
	},
	{
		Key:     CfgSLAThresholds,
		Title:   "SLA alert thresholds",
		Version: slaThresholdsVersion,
		Normalize: func(raw string) (string, error) {
			if err := checkSettingsVersion(raw, slaThresholdsVersion); err != nil {
				return "", err
			}
			var c SLAThresholdConfig
			if err := json.Unmarshal([]byte(raw), &c); err != nil {
				return "", fmt.Errorf("SLA thresholds: %w", err)
			}
			norm, err := c.Normalize()
			if err != nil {
				return "", fmt.Errorf("SLA thresholds: %w", err)
			}
			return norm.JSON(), nil
		},
	},
}

// SettingsDocuments lists every registered feature settings document.
func SettingsDocuments() []SettingsDocument {
	out := make([]SettingsDocument, len(settingsDocuments))
	copy(out, settingsDocuments)
	return out
}

// LookupSettingsDocument finds a registered document by key.
func LookupSettingsDocument(key string) (SettingsDocument, bool) {
	for i := range settingsDocuments {
		if settingsDocuments[i].Key == key {
			return settingsDocuments[i], true
		}
	}
	return SettingsDocument{}, false
}

// checkSettingsVersion rejects documents written by a newer TicketPulse, whose
// fields this build may not understand.
func checkSettingsVersion(raw string, current int) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var v struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return fmt.Errorf("not a settings document: %w", err)
	}
	if v.Version > current {
		return fmt.Errorf("settings version %d is newer than this TicketPulse supports (%d); upgrade TicketPulse first", v.Version, current)
	}
	return nil
}
