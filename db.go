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
	image_id   INTEGER,
	created_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE TABLE IF NOT EXISTS images (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	path       TEXT NOT NULL,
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
	ImageID   sql.NullInt64
	CreatedAt string
}

// Image is a copied image persisted in the database. Path is the filename
// stored under ~/.superdoutor/img (relative to that dir), after any
// collision-renaming.
type Image struct {
	ID        int64
	Path      string
	Model     string
	CreatedAt string
}

// DBPath returns the default database path in the current working directory.
func DBPath() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.Join(cwd, "superdoutor.db"), nil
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
	if err := ensureColumn(db, "prompts", "model", "TEXT NOT NULL DEFAULT 'user'"); err != nil {
		return err
	}
	if err := ensureColumn(db, "prompts", "image_id", "INTEGER"); err != nil {
		return err
	}
	return ensureColumn(db, "images", "model", "TEXT NOT NULL DEFAULT 'user'")
}

func ensureColumn(db *sql.DB, table, column, definition string) error {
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
			"ALTER TABLE " + table + " ADD COLUMN " + column + " " + definition,
		); err != nil {
			return err
		}
	}
	return nil
}

// List returns every prompt ordered by id.
func List(db *sql.DB) ([]Prompt, error) {
	rows, err := db.Query("SELECT id, positive, negative, model, image_id, created_at FROM prompts ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Prompt
	for rows.Next() {
		var p Prompt
		if err := rows.Scan(&p.ID, &p.Positive, &p.Negative, &p.Model, &p.ImageID, &p.CreatedAt); err != nil {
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
		"SELECT id, positive, negative, model, image_id, created_at FROM prompts WHERE id = ?",
		id,
	).Scan(&p.ID, &p.Positive, &p.Negative, &p.Model, &p.ImageID, &p.CreatedAt)
	if err == sql.ErrNoRows {
		return p, fmt.Errorf("prompt %d not found", id)
	}
	return p, err
}

// CreateImage inserts a new image record and returns it with its generated id.
func CreateImage(db *sql.DB, path, model string) (Image, error) {
	var img Image
	if model == "" {
		model = "user"
	}
	res, err := db.Exec(
		"INSERT INTO images (path, model, created_at) VALUES (?, ?, datetime('now'))",
		path, model,
	)
	if err != nil {
		return img, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return img, err
	}
	img.ID = id
	img.Path = path
	img.Model = model
	return img, nil
}

// GetImage returns a single image by id.
func GetImage(db *sql.DB, id int64) (Image, error) {
	var img Image
	err := db.QueryRow(
		"SELECT id, path, model, created_at FROM images WHERE id = ?",
		id,
	).Scan(&img.ID, &img.Path, &img.Model, &img.CreatedAt)
	if err == sql.ErrNoRows {
		return img, fmt.Errorf("image %d not found", id)
	}
	return img, err
}

// ListImages returns every image ordered by id.
func ListImages(db *sql.DB) ([]Image, error) {
	rows, err := db.Query("SELECT id, path, model, created_at FROM images ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Image
	for rows.Next() {
		var img Image
		if err := rows.Scan(&img.ID, &img.Path, &img.Model, &img.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, rows.Err()
}

func openDB(path string) (*sql.DB, error) {
	if path == "" {
		p, err := DBPath()
		if err != nil {
			return nil, err
		}
		path = p
	}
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

// Create inserts a new prompt duplet linked to imageID and returns it with
// its generated id. The image must exist.
func Create(db *sql.DB, positive, negative, model string, imageID int64) (Prompt, error) {
	var p Prompt
	if imageID <= 0 {
		return p, fmt.Errorf("--imageid is required")
	}
	if _, err := GetImage(db, imageID); err != nil {
		return p, err
	}
	if model == "" {
		model = "user"
	}
	res, err := db.Exec(
		"INSERT INTO prompts (positive, negative, model, image_id, created_at) VALUES (?, ?, ?, ?, datetime('now'))",
		positive, negative, model, imageID,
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
	p.ImageID = sql.NullInt64{Int64: imageID, Valid: true}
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
