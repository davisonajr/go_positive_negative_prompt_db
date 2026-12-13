package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "github.com/mattn/go-sqlite3"
)

// schema is applied on init; the prompts table holds one row per duplet.
const schema = `
CREATE TABLE IF NOT EXISTS prompts (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	positive   TEXT NOT NULL,
	negative   TEXT NOT NULL,
	model      TEXT NOT NULL DEFAULT 'user',
	created_at TEXT NOT NULL DEFAULT (datetime('now'))
);
`

// Prompt is a positive/negative prompt duplet persisted in the database.
type Prompt struct {
	ID        int64
	Positive  string
	Negative  string
	Model     string
	CreatedAt string
}

// DBPath returns the default database path under ~/.superdoutor/.
func DBPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".superdoutor", "superdoutor.db"), nil
}

// Open ensures the parent directory exists and opens the sqlite database,
// returning an error if the database cannot be reached.
func Open(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Init creates the ~/.superdoutor folder and ensures the prompts table matches.
func Init(path string) error {
	db, err := Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	return ensureSchema(db)
}

func ensureSchema(db *sql.DB) error {
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	return ensureColumn(db, "prompts", "model")
}

func ensureColumn(db *sql.DB, table, column string) error {
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return err
	}
	defer rows.Close()

	var found bool
	for rows.Next() {
		var (
			cid      int
			name     string
			dataType string
			notNull  int
			dflt     sql.NullString
			pk       int
		)
		if err := rows.Scan(&cid, &name, &dataType, &notNull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			found = true
			break
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !found {
		if _, err := db.Exec(
			"ALTER TABLE " + table + " ADD COLUMN " + column + " TEXT NOT NULL DEFAULT 'user'",
		); err != nil {
			return err
		}
	}
	return nil
}

// List returns every prompt ordered by id.
func List(db *sql.DB) ([]Prompt, error) {
	rows, err := db.Query("SELECT id, positive, negative, model, created_at FROM prompts ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Prompt
	for rows.Next() {
		var p Prompt
		if err := rows.Scan(&p.ID, &p.Positive, &p.Negative, &p.Model, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Get returns a single prompt by id.
func Get(db *sql.DB, id int64) (Prompt, error) {
	var p Prompt
	err := db.QueryRow(
		"SELECT id, positive, negative, model, created_at FROM prompts WHERE id = ?",
		id,
	).Scan(&p.ID, &p.Positive, &p.Negative, &p.Model, &p.CreatedAt)
	if err == sql.ErrNoRows {
		return p, fmt.Errorf("prompt %d not found", id)
	}
	return p, err
}

func openDB(path string) (*sql.DB, error) {
	db, err := Open(path)
	if err != nil {
		return nil, err
	}
	if err := ensureSchema(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Create inserts a new prompt duplet and returns it with its generated id.
func Create(db *sql.DB, positive, negative, model string) (Prompt, error) {
	var p Prompt
	res, err := db.Exec(
		"INSERT INTO prompts (positive, negative, model, created_at) VALUES (?, ?, ?, datetime('now'))",
		positive, negative, model,
	)
	if err != nil {
		return p, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return p, err
	}
	p.ID = id
	p.Positive = positive
	p.Negative = negative
	p.Model = model
	return p, nil
}

// Update replaces the given field(s) of an existing prompt.
// If both positive and negative are empty, nothing is changed.
func Update(db *sql.DB, id int64, positive, negative string) (Prompt, error) {
	p, err := Get(db, id)
	if err != nil {
		return p, err
	}
	if positive != "" {
		p.Positive = positive
	}
	if negative != "" {
		p.Negative = negative
	}
	if p.Positive == "" && p.Negative == "" {
		return p, nil
	}
	_, err = db.Exec(
		"UPDATE prompts SET positive = COALESCE(NULLIF(?, ''), positive), negative = COALESCE(NULLIF(?, ''), negative) WHERE id = ?",
		positive, negative, id,
	)
	if err != nil {
		return p, err
	}
	return p, nil
}

// Delete removes a prompt by id.
func Delete(db *sql.DB, id int64) error {
	res, err := db.Exec("DELETE FROM prompts WHERE id = ?", id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("prompt %d not found", id)
	}
	return nil
}
