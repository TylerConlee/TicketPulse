package db

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestForeignKeysEnforcedOnEveryConnection(t *testing.T) {
	database := InitDB(filepath.Join(t.TempDir(), "fk.db"))
	defer func() { _ = database.Close() }()

	_, err := database.Exec(`INSERT INTO users (email, name, role) VALUES ('a@x.test', 'A', 'agent')`)
	require.NoError(t, err)
	var uid int
	require.NoError(t, database.QueryRow(`SELECT id FROM users WHERE email = 'a@x.test'`).Scan(&uid))
	_, err = database.Exec(`INSERT INTO user_tag_alerts (user_id, tag, slack_channel_id, alert_type) VALUES (?, 'vip', 'C1', 'new_ticket')`, uid)
	require.NoError(t, err)

	// Exercise several pooled connections: each must enforce foreign keys.
	var wg sync.WaitGroup
	errs := make(chan error, maxOpenConns*2)
	for i := 0; i < maxOpenConns*2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := database.Exec(`INSERT INTO user_tag_alerts (user_id, tag, slack_channel_id, alert_type) VALUES (999999, 'x', 'C', 'new_ticket')`)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		assert.Error(t, err, "insert for a missing user must be rejected")
	}

	// ON DELETE CASCADE now works.
	_, err = database.Exec(`DELETE FROM users WHERE id = ?`, uid)
	require.NoError(t, err)
	var n int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM user_tag_alerts`).Scan(&n))
	assert.Equal(t, 0, n)
}

// Page loads read while the poller writes; with several connections neither
// side may fail with "database is locked".
func TestConcurrentReadsAndWrites(t *testing.T) {
	database := InitDB(filepath.Join(t.TempDir(), "busy.db"))
	defer func() { _ = database.Close() }()
	_, err := database.Exec(`INSERT INTO users (email, name, role) VALUES ('w@x.test', 'W', 'agent')`)
	require.NoError(t, err)

	var wg sync.WaitGroup
	errs := make(chan error, 400)
	for w := 0; w < 4; w++ {
		wg.Add(2)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				_, err := database.Exec(`INSERT INTO alert_logs (user_id, ticket_id, tag, alert_type) VALUES (1, ?, 't', 'new_ticket')`, w*1000+i)
				errs <- err
			}
		}(w)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				var n int
				errs <- database.QueryRow(`SELECT COUNT(*) FROM alert_logs`).Scan(&n)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	var n int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM alert_logs`).Scan(&n))
	assert.Equal(t, 200, n)
}

func TestDSN(t *testing.T) {
	assert.Equal(t, "/data/tp.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate", dsn("/data/tp.db"))
	assert.Equal(t, "file:x?mode=memory&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate", dsn("file:x?mode=memory"))
}
