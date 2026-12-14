package db

import (
	"context"
	"database/sql"
	"embed"
	"log"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var embedMigrations embed.FS

var DB *SQLDatabase

type Database interface {
	QueryRow(query string, args ...interface{}) *sql.Row
	Exec(query string, args ...interface{}) (sql.Result, error)
	Query(query string, args ...interface{}) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
	Select(dest interface{}, query string, args ...interface{}) error
	NamedExec(query string, arg interface{}) (sql.Result, error)
	Get(dest interface{}, query string, args ...interface{}) error
	Close() error
	Beginx() (*sqlx.Tx, error)
	Preparex(query string) (*sqlx.Stmt, error)
	GetDB() *sqlx.DB
}

type SQLDatabase struct {
	DB *sqlx.DB
}

func NewDatabase() Database {
	return DB
}

func (s *SQLDatabase) Close() error {
	return s.DB.Close()
}

func (s *SQLDatabase) Beginx() (*sqlx.Tx, error) {
	return s.DB.Beginx()
}

func (s *SQLDatabase) Preparex(query string) (*sqlx.Stmt, error) {
	return s.DB.Preparex(query)
}

func (s *SQLDatabase) GetDB() *sqlx.DB {
	return s.DB
}

func (s *SQLDatabase) QueryRow(query string, args ...interface{}) *sql.Row {
	return s.DB.QueryRow(query, args...)
}

func (s *SQLDatabase) Exec(query string, args ...interface{}) (sql.Result, error) {
	return s.DB.Exec(query, args...)
}

func (s *SQLDatabase) Query(query string, args ...interface{}) (*sql.Rows, error) {
	return s.DB.Query(query, args...)
}

func (s *SQLDatabase) Select(dest interface{}, query string, args ...interface{}) error {
	return s.DB.Select(dest, query, args...)
}

func (s *SQLDatabase) NamedExec(query string, arg interface{}) (sql.Result, error) {
	return s.DB.NamedExec(query, arg)
}

func (s *SQLDatabase) Get(dest interface{}, query string, args ...interface{}) error {
	return s.DB.Get(dest, query, args...)
}

func (s *SQLDatabase) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	return s.DB.ExecContext(ctx, query, args...)
}

func (s *SQLDatabase) QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row {
	return s.DB.QueryRowContext(ctx, query, args...)
}

// maxOpenConns lets page loads read while the poller writes (WAL allows
// concurrent readers). Writers still take turns: _txlock=immediate makes a
// transaction claim the write lock up front, and busy_timeout makes others
// wait for it instead of failing.
const maxOpenConns = 4

// dsn adds the per-connection settings. PRAGMAs run with db.Exec only apply to
// whichever pooled connection happened to run them, so they go in the DSN,
// which applies them to every connection the pool opens.
func dsn(path string) string {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate"
}

func isMemoryDB(path string) bool {
	return path == ":memory:" || strings.Contains(path, "mode=memory")
}

func InitDB(filepath string) *SQLDatabase {
	db, err := sqlx.Open("sqlite", dsn(filepath))
	if err != nil {
		log.Fatal("Error opening database:", err)
	}

	if isMemoryDB(filepath) {
		// Each connection to ":memory:" is a separate, empty database.
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	} else {
		db.SetMaxOpenConns(maxOpenConns)
		db.SetMaxIdleConns(maxOpenConns)
		// WAL is a property of the database file, so setting it once is enough.
		if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
			log.Printf("Warning: failed to enable WAL mode: %v", err)
		}
	}

	sqlDB := &SQLDatabase{DB: db}

	if err := runMigrations(db.DB); err != nil {
		log.Fatal("Error running migrations:", err)
	}

	DB = sqlDB
	return sqlDB
}

func runMigrations(db *sql.DB) error {
	goose.SetBaseFS(embedMigrations)

	if err := goose.SetDialect("sqlite3"); err != nil {
		return err
	}

	if err := goose.Up(db, "migrations"); err != nil {
		return err
	}
	return runDataMigrations(db)
}
