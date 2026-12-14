package models

import (
	"database/sql"
	"fmt"

	"github.com/TylerConlee/TicketPulse/db"
)

// Database is a package-level variable to hold the database instance.
var Database db.Database

// SetDatabase sets the package-level Database variable to the provided database instance.
func SetDatabase(database db.Database) {
	Database = database
}

type Configuration struct {
	Key   string
	Value string
}

// GetConfiguration retrieves a configuration value by key from the database.
// Sensitive values are automatically decrypted.
func GetConfiguration(db db.Database, key string) (string, error) {
	var value string
	err := db.QueryRow("SELECT value FROM configuration WHERE key = ?", key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", nil
	} else if err != nil {
		return "", err
	}

	if SensitiveKeys[key] {
		decrypted, err := decrypt(value)
		if err != nil {
			// Returning the ciphertext would send it to Slack or Zendesk as if it
			// were the credential. This happens when SESSION_KEY changes (or is
			// unset, which picks a random key on every start).
			return "", fmt.Errorf("cannot decrypt stored %s (was SESSION_KEY changed? re-enter it in Settings): %w", key, err)
		}
		return decrypted, nil
	}

	return value, nil
}

// SetConfiguration sets a configuration value by key in the database.
// Sensitive values are automatically encrypted before storage.
func SetConfiguration(db db.Database, key, value string) error {
	storeValue := value
	if SensitiveKeys[key] && value != "" {
		encrypted, err := encrypt(value)
		if err != nil {
			return err
		}
		storeValue = encrypted
	}

	_, err := db.Exec(`
        INSERT INTO configuration (key, value) VALUES (?, ?)
        ON CONFLICT(key) DO UPDATE SET value=excluded.value
    `, key, storeValue)
	return err
}

// GetAllConfigurations retrieves all configuration values from the database.
// Sensitive values are automatically decrypted.
func GetAllConfigurations(db db.Database) (map[string]string, error) {
	rows, err := db.Query("SELECT key, value FROM configuration")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	configs := make(map[string]string)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		if SensitiveKeys[key] {
			decrypted, err := decrypt(value)
			if err == nil {
				value = decrypted
			}
		}
		configs[key] = value
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return configs, nil
}
