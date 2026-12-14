package main

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "github.com/mattn/go-sqlite3"
)

// schema is applied on init; the prompts table holds one row per duplet.
// Schema itself is unchanged from the legacy DB (migrations keep working).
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
// stored under the image dir, after any collision-renaming.
type Image struct {
	ID        int64
	Path      string
	Model     string
	CreatedAt string
}

// ListOptions are the shared paging/filter options for list commands.
// ImageID is nil when no image filter is requested.
type ListOptions struct {
	Limit   int
	Offset  int
	Search  string
	Model   string
	ImageID *int64
}

// DBPath returns the canonical default DB path:
// SUPERDOUTOR_DB env > ~/.superdoutor/superdoutor.db.
func DBPath() (string, error) {
	if p := os.Getenv("SUPERDOUTOR_DB"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".superdoutor", "superdoutor.db"), nil
}

// resolveDBPath resolves flag > SUPERDOUTOR_DB > ~/.superdoutor/superdoutor.db.
func resolveDBPath(flagVal string) (string, error) {
	if flagVal != "" {
		return flagVal, nil
	}
	return DBPath()
}

// imageDir resolves the image directory: SUPERDOUTOR_IMAGE_DIR env >
// <dbdir>/img. Same result as ~/.superdoutor/img at the canonical default.
func imageDir(dbPath string) (string, error) {
	if p := os.Getenv("SUPERDOUTOR_IMAGE_DIR"); p != "" {
		return p, nil
	}
	return filepath.Join(filepath.Dir(dbPath), "img"), nil
}

// legacyDBPath returns ./superdoutor.db in the CWD when it exists and differs
// from the resolved path, else "".
func legacyDBPath(resolved string) string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	legacy := filepath.Join(cwd, "superdoutor.db")
	if _, err := os.Stat(legacy); err != nil {
		return ""
	}
	absLegacy, err1 := filepath.Abs(legacy)
	absResolved, err2 := filepath.Abs(resolved)
	if err1 == nil && err2 == nil {
		if filepath.Clean(absLegacy) == filepath.Clean(absResolved) {
			return ""
		}
	}
	return legacy
}

// legacyWarning builds the remediation warning for a legacy CWD DB.
func legacyWarning(legacy, resolved string) string {
	return fmt.Sprintf("legacy database %s found in the current directory; it differs from the resolved database %s — pass --db ./superdoutor.db to keep using it, or move it with 'mv ./superdoutor.db %s'", legacy, resolved, resolved)
}

// Open opens (creating if needed by the sqlite driver) a database file,
// creating parent dirs and pinging it. Used by init; not for read commands.
func Open(path string) (*sql.DB, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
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

// Init creates the DB file if absent and ensures the schema matches.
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
		if _, err := db.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + definition); err != nil {
			return err
		}
	}
	return nil
}

// OpenExisting opens an existing DB for read/write commands. It fails
// not_initialized when the file is absent (never silently creates one);
// otherwise it applies schema migrations.
func OpenExisting(path string) (*sql.DB, error) {
	if path == "" {
		p, err := resolveDBPath("")
		if err != nil {
			return nil, err
		}
		path = p
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil, notInitializedError(path)
	} else if err != nil {
		return nil, runtimeErr("io", fmt.Sprintf("cannot stat database path %s: %v", path, err), "check the path or run 'superdoutor status'", map[string]interface{}{"db_path": path}, false)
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

// openReadOnly opens an existing DB read-only (status counts). Never creates
// the file and never mutates schema.
func openReadOnly(path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	dsn := u.String()
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func countRows(db *sql.DB, table string) (int, error) {
	var n int
	err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n)
	return n, err
}

// ListPrompts returns a paginated page of prompts plus the total count.
func ListPrompts(db *sql.DB, opts ListOptions) ([]Prompt, int, error) {
	where := "WHERE 1=1"
	args := []interface{}{}
	if opts.Search != "" {
		where += " AND (positive LIKE ? OR negative LIKE ?)"
		like := "%" + opts.Search + "%"
		args = append(args, like, like)
	}
	if opts.Model != "" {
		where += " AND model = ?"
		args = append(args, opts.Model)
	}
	if opts.ImageID != nil {
		where += " AND image_id = ?"
		args = append(args, *opts.ImageID)
	}
	var total int
	if err := db.QueryRow("SELECT COUNT(*) FROM prompts "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}
	limit := opts.Limit
	if limit < 0 {
		limit = 0
	}
	qargs := append(append([]interface{}{}, args...), limit, offset)
	rows, err := db.Query("SELECT id, positive, negative, model, image_id, created_at FROM prompts "+where+" ORDER BY id LIMIT ? OFFSET ?", qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Prompt{}
	for rows.Next() {
		var p Prompt
		if err := rows.Scan(&p.ID, &p.Positive, &p.Negative, &p.Model, &p.ImageID, &p.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	return out, total, rows.Err()
}

// ListImages returns a paginated page of images plus the total count.
func ListImages(db *sql.DB, opts ListOptions) ([]Image, int, error) {
	where := "WHERE 1=1"
	args := []interface{}{}
	if opts.Search != "" {
		where += " AND (path LIKE ? OR model LIKE ?)"
		like := "%" + opts.Search + "%"
		args = append(args, like, like)
	}
	if opts.Model != "" {
		where += " AND model = ?"
		args = append(args, opts.Model)
	}
	if opts.ImageID != nil {
		where += " AND id = ?"
		args = append(args, *opts.ImageID)
	}
	var total int
	if err := db.QueryRow("SELECT COUNT(*) FROM images "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}
	limit := opts.Limit
	if limit < 0 {
		limit = 0
	}
	qargs := append(append([]interface{}{}, args...), limit, offset)
	rows, err := db.Query("SELECT id, path, model, created_at FROM images "+where+" ORDER BY id LIMIT ? OFFSET ?", qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Image{}
	for rows.Next() {
		var img Image
		if err := rows.Scan(&img.ID, &img.Path, &img.Model, &img.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, img)
	}
	return out, total, rows.Err()
}

// List returns every prompt ordered by id (TUI internal use only).
func List(db *sql.DB) ([]Prompt, error) {
	rows, err := db.Query("SELECT id, positive, negative, model, image_id, created_at FROM prompts ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Prompt{}
	for rows.Next() {
		var p Prompt
		if err := rows.Scan(&p.ID, &p.Positive, &p.Negative, &p.Model, &p.ImageID, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func promptNotFound(id int64) *ErrorInfo {
	return notFoundErr(fmt.Sprintf("prompt %d not found", id),
		"run 'superdoutor list' (optionally --search <text>) and pass a returned id",
		map[string]interface{}{"prompt_id": id})
}

func imageNotFound(id int64) *ErrorInfo {
	return notFoundErr(fmt.Sprintf("image %d not found", id),
		"run 'superdoutor image copy --path <file> --model <m>' first and pass its returned id, or list existing ids with 'superdoutor image list'",
		map[string]interface{}{"image_id": id})
}

// Get returns a single prompt by id.
func Get(db *sql.DB, id int64) (Prompt, error) {
	var p Prompt
	err := db.QueryRow("SELECT id, positive, negative, model, image_id, created_at FROM prompts WHERE id = ?", id).
		Scan(&p.ID, &p.Positive, &p.Negative, &p.Model, &p.ImageID, &p.CreatedAt)
	if err == sql.ErrNoRows {
		return p, promptNotFound(id)
	}
	return p, err
}

// GetImage returns a single image by id.
func GetImage(db *sql.DB, id int64) (Image, error) {
	var img Image
	err := db.QueryRow("SELECT id, path, model, created_at FROM images WHERE id = ?", id).
		Scan(&img.ID, &img.Path, &img.Model, &img.CreatedAt)
	if err == sql.ErrNoRows {
		return img, imageNotFound(id)
	}
	return img, err
}

// CreateImage inserts a new image record and returns it (with created_at).
func CreateImage(db *sql.DB, path, model string) (Image, error) {
	res, err := db.Exec("INSERT INTO images (path, model, created_at) VALUES (?, ?, datetime('now'))", path, model)
	if err != nil {
		return Image{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Image{}, err
	}
	return GetImage(db, id)
}

// Create inserts a new prompt duplet linked to imageID. The image must exist.
func Create(db *sql.DB, positive, negative, model string, imageID int64) (Prompt, error) {
	if _, err := GetImage(db, imageID); err != nil {
		return Prompt{}, err
	}
	res, err := db.Exec("INSERT INTO prompts (positive, negative, model, image_id, created_at) VALUES (?, ?, ?, ?, datetime('now'))", positive, negative, model, imageID)
	if err != nil {
		return Prompt{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Prompt{}, err
	}
	return Get(db, id)
}

// Update replaces the given non-empty field(s) and returns the full prompt.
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
	if _, err := db.Exec("UPDATE prompts SET positive = ?, negative = ? WHERE id = ?", p.Positive, p.Negative, id); err != nil {
		return p, err
	}
	return Get(db, id)
}

// Delete removes a prompt and returns the pre-delete snapshot.
func Delete(db *sql.DB, id int64) (Prompt, error) {
	p, err := Get(db, id)
	if err != nil {
		return p, err
	}
	res, err := db.Exec("DELETE FROM prompts WHERE id = ?", id)
	if err != nil {
		return p, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return p, err
	}
	if n == 0 {
		return p, promptNotFound(id)
	}
	return p, nil
}

// listPage builds the paged map for a prompt listing (full DTO items).
func listPage(items []Prompt, total, limit, offset int) map[string]interface{} {
	count := len(items)
	prompts := make([]PromptDTO, 0, count)
	for _, p := range items {
		prompts = append(prompts, PromptDTOFrom(p))
	}
	return map[string]interface{}{
		"items": prompts, "total": total, "count": count,
		"limit": limit, "offset": offset, "has_more": offset+count < total,
	}
}

// listImagePage builds the paged map for an image listing.
func listImagePage(items []Image, total, limit, offset int, dbPath string) map[string]interface{} {
	count := len(items)
	dir, _ := imageDir(dbPath)
	images := make([]ImageDTO, 0, count)
	for _, img := range items {
		dto := ImageDTOFrom(img)
		if dir != "" {
			fp := filepath.Join(dir, img.Path)
			dto.FullPath = fp
			if fi, err := os.Stat(fp); err == nil {
				dto.Bytes = fi.Size()
			}
		}
		images = append(images, dto)
	}
	return map[string]interface{}{
		"items": images, "total": total, "count": count,
		"limit": limit, "offset": offset, "has_more": offset+count < total,
	}
}
