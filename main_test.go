package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func runCLI(t *testing.T, args ...string) (int, map[string]interface{}) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	code := run(args, &outBuf, &errBuf)
	raw := outBuf.String()
	if code != 0 {
		if outBuf.Len() != 0 {
			t.Fatalf("args %v: failure must write only to stderr, got stdout %q", args, raw)
		}
		raw = errBuf.String()
	} else if errBuf.Len() != 0 {
		t.Fatalf("args %v: success must write only to stdout, got stderr %q", args, errBuf.String())
	}
	var env map[string]interface{}
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &env); err != nil {
		t.Fatalf("args %v: output is not one JSON envelope (%v): %q", args, err, raw)
	}
	if env["schema_version"] != float64(1) {
		t.Fatalf("args %v: schema_version = %v, want 1", args, env["schema_version"])
	}
	if code == 0 {
		if env["ok"] != true {
			t.Fatalf("args %v: ok = %v, want true", args, env["ok"])
		}
		if _, ok := env["warnings"]; !ok {
			t.Fatalf("args %v: success envelope missing warnings", args)
		}
		if _, ok := env["next_actions"]; !ok {
			t.Fatalf("args %v: success envelope missing next_actions", args)
		}
	} else {
		if env["ok"] != false {
			t.Fatalf("args %v: ok = %v, want false", args, env["ok"])
		}
		errObj, _ := env["error"].(map[string]interface{})
		if errObj == nil || errObj["hint"] == nil || errObj["hint"] == "" {
			t.Fatalf("args %v: failure envelope missing error.hint: %v", args, env)
		}
		if na, ok := env["next_actions"].([]interface{}); !ok || len(na) == 0 {
			t.Fatalf("args %v: failure envelope missing next_actions: %v", args, env)
		}
	}
	return code, env
}

func dataOf(t *testing.T, env map[string]interface{}) map[string]interface{} {
	t.Helper()
	d, ok := env["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("data is not an object: %v", env["data"])
	}
	return d
}

func errOf(t *testing.T, env map[string]interface{}) map[string]interface{} {
	t.Helper()
	e, ok := env["error"].(map[string]interface{})
	if !ok {
		t.Fatalf("error is not an object: %v", env)
	}
	return e
}

func nextCommands(env map[string]interface{}) []string {
	out := []string{}
	for _, v := range env["next_actions"].([]interface{}) {
		m := v.(map[string]interface{})
		out = append(out, fmt.Sprintf("%v", m["command"]))
	}
	return out
}

func anyNext(env map[string]interface{}, substr string) bool {
	for _, c := range nextCommands(env) {
		if strings.Contains(c, substr) {
			return true
		}
	}
	return false
}

// setupEnv points HOME at a temp dir, clears env overrides, and chdirs to a
// fresh temp workdir (so no legacy ./superdoutor.db interferes). Test must
// not be parallel (env/cwd/stdin globals).
func setupEnv(t *testing.T) (home, work string) {
	t.Helper()
	home = t.TempDir()
	work = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SUPERDOUTOR_DB", "")
	t.Setenv("SUPERDOUTOR_IMAGE_DIR", "")
	t.Setenv("SUPERDOUTOR_COMFYUI_SERVER", "")
	t.Chdir(work)
	return home, work
}

func seedImage(t *testing.T, work string) int64 {
	t.Helper()
	src := filepath.Join(work, "pic.png")
	if err := os.WriteFile(src, []byte("fake-image-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, env := runCLI(t, "image", "copy", "--path", src, "--model", "m1")
	if code != 0 {
		t.Fatalf("image copy failed: %v", env)
	}
	d := dataOf(t, env)
	if d["bytes"] != float64(len("fake-image-bytes")) || d["full_path"] == "" || d["path"] != "pic.png" {
		t.Fatalf("image copy data = %v", d)
	}
	if nested := d["image"].(map[string]interface{}); nested["path"] != "pic.png" {
		t.Fatalf("nested image = %v", nested)
	}
	if !anyNext(env, fmt.Sprintf("--image-id %v", int64(d["id"].(float64)))) {
		t.Fatalf("image copy next_actions should carry real id: %v", nextCommands(env))
	}
	return int64(d["id"].(float64))
}

func seedPrompt(t *testing.T, imageID int64, pos, neg, model string) int64 {
	t.Helper()
	code, env := runCLI(t, "create", "--positive", pos, "--negative", neg,
		"--image-id", fmt.Sprintf("%d", imageID), "--model", model)
	if code != 0 {
		t.Fatalf("create failed: %v", env)
	}
	return int64(dataOf(t, env)["id"].(float64))
}

// ---------------------------------------------------------------------------
// envelope workflow + exit codes
// ---------------------------------------------------------------------------

func TestWorkflowEnvelope(t *testing.T) {
	home, work := setupEnv(t)
	dbPath := filepath.Join(home, ".superdoutor", "superdoutor.db")

	// status on fresh HOME: success, uninitialized, creates nothing.
	code, env := runCLI(t, "status")
	if code != 0 {
		t.Fatalf("fresh status exit=%d env=%v", code, env)
	}
	d := dataOf(t, env)
	if d["initialized"] != false || d["db_exists"] != false || d["db_path"] != dbPath || d["prompts_count"] != float64(0) {
		t.Fatalf("fresh status data=%v", d)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("status must not create the DB file (stat err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(work, "superdoutor.db")); !os.IsNotExist(err) {
		t.Fatalf("status must not create ./superdoutor.db")
	}

	// list before init: not_initialized exit 1 pointing at init.
	code, env = runCLI(t, "list")
	if code != 1 || errOf(t, env)["code"] != "not_initialized" || !anyNext(env, "superdoutor init") {
		t.Fatalf("list before init: code=%d env=%v", code, env)
	}

	code, env = runCLI(t, "init")
	if code != 0 {
		t.Fatalf("init: %v", env)
	}
	d = dataOf(t, env)
	if d["db_created"] != true || d["db_path"] != dbPath {
		t.Fatalf("init data=%v", d)
	}
	if _, err := os.Stat(filepath.Join(work, "superdoutor.db")); !os.IsNotExist(err) {
		t.Fatalf("init must not create ./superdoutor.db in CWD")
	}

	// empty list is success with creation flow.
	code, env = runCLI(t, "list")
	if code != 0 {
		t.Fatalf("empty list: %v", env)
	}
	d = dataOf(t, env)
	if d["total"] != float64(0) || d["has_more"] != false || len(d["items"].([]interface{})) != 0 {
		t.Fatalf("empty list data=%v", d)
	}
	if !anyNext(env, "image copy") {
		t.Fatalf("empty list next_actions=%v", nextCommands(env))
	}

	imgID := seedImage(t, work)
	longPos := "a very long positive prompt that definitely exceeds thirty characters"
	pid := seedPrompt(t, imgID, longPos, "neg", "m1")

	code, env = runCLI(t, "get", "--id", fmt.Sprintf("%d", pid))
	if code != 0 {
		t.Fatalf("get: %v", env)
	}
	d = dataOf(t, env)
	if d["positive"] != longPos || d["model"] != "m1" || d["image_id"] != float64(imgID) {
		t.Fatalf("get data=%v", d)
	}
	if !anyNext(env, fmt.Sprintf("generate --prompt-id %d", pid)) {
		t.Fatalf("get next_actions=%v", nextCommands(env))
	}

	code, env = runCLI(t, "update", "--id", fmt.Sprintf("%d", pid), "--negative", "new-neg")
	if code != 0 || dataOf(t, env)["negative"] != "new-neg" || dataOf(t, env)["positive"] != longPos {
		t.Fatalf("update: code=%d env=%v", code, env)
	}

	code, env = runCLI(t, "delete", "--id", fmt.Sprintf("%d", pid))
	if code != 0 {
		t.Fatalf("delete: %v", env)
	}
	d = dataOf(t, env)
	if d["deleted"] != true || d["prompt"].(map[string]interface{})["id"] != float64(pid) {
		t.Fatalf("delete data=%v", d)
	}
	if code, _ = runCLI(t, "get", "--id", fmt.Sprintf("%d", pid)); code != 3 {
		t.Fatalf("get deleted exit=%d want 3", code)
	}
}

func TestExitCodesHelpAndValidation(t *testing.T) {
	setupEnv(t)

	if code, env := runCLI(t); code != 2 || errOf(t, env)["code"] != "validation" || !anyNext(env, "guide") {
		t.Fatalf("no args: code=%d env=%v", code, env)
	}
	code, env := runCLI(t, "frobnicate")
	if code != 2 {
		t.Fatalf("unknown command exit=%d env=%v", code, env)
	}
	if details := errOf(t, env)["details"].(map[string]interface{}); details["commands"] == nil {
		t.Fatalf("unknown command details=%v", details)
	}
	// help variants: stdout JSON, exit 0 (runCLI enforces stream routing).
	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}, {"help", "create"}, {"create", "--help"}, {"create", "-h"}} {
		code, env = runCLI(t, args...)
		if code != 0 || env["command"] != "help" {
			t.Fatalf("help %v: code=%d env=%v", args, code, env)
		}
	}
	if code, env = runCLI(t, "help", "nope"); code != 2 {
		t.Fatalf("help unknown exit=%d env=%v", code, env)
	}
	for _, args := range [][]string{{"--version"}, {"version"}} {
		code, env = runCLI(t, args...)
		if code != 0 || dataOf(t, env)["version"] == nil {
			t.Fatalf("version %v: code=%d env=%v", args, code, env)
		}
	}
	// non-TTY tui (piped writers in-process) -> validation exit 2 with list hint.
	code, env = runCLI(t, "tui")
	if code != 2 || errOf(t, env)["code"] != "validation" || !anyNext(env, "superdoutor list") ||
		!strings.Contains(errOf(t, env)["hint"].(string), "get") {
		t.Fatalf("tui guard: code=%d env=%v", code, env)
	}
	// validation: missing model / missing flags / unknown flag / positional.
	runCLI(t, "init")
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"create", "--positive", "p", "--negative", "n", "--image-id", "1"}, 2},
		{[]string{"create", "--positive", "p"}, 2},
		{[]string{"get"}, 2},
		{[]string{"list", "--bogus", "1"}, 2},
		{[]string{"list", "extra"}, 2},
		{[]string{"image", "copy", "--path", "x.png"}, 2},
	} {
		if code, env = runCLI(t, tc.args...); code != tc.code {
			t.Fatalf("%v exit=%d want %d env=%v", tc.args, code, tc.code, env)
		}
	}
	// not found: prompt and image.
	code, env = runCLI(t, "get", "--id", "99")
	if code != 3 || errOf(t, env)["code"] != "not_found" || !strings.Contains(errOf(t, env)["hint"].(string), "list") {
		t.Fatalf("get missing: code=%d env=%v", code, env)
	}
	code, env = runCLI(t, "create", "--positive", "p", "--negative", "n", "--image-id", "99", "--model", "m")
	if code != 3 || !strings.Contains(errOf(t, env)["hint"].(string), "image copy") {
		t.Fatalf("create missing image: code=%d env=%v", code, env)
	}
	// missing --image-id: hint says copy first.
	code, env = runCLI(t, "create", "--positive", "p", "--negative", "n", "--model", "m")
	if code != 2 || !anyNext(env, "image copy") {
		t.Fatalf("create no image-id: code=%d env=%v", code, env)
	}
}

// ---------------------------------------------------------------------------
// flags + paths
// ---------------------------------------------------------------------------

func TestFlagFormsAndPathPrecedence(t *testing.T) {
	home, work := setupEnv(t)
	alt := filepath.Join(work, "alt.db")

	// --db / -d before the subcommand, and per-command --db.
	for _, args := range [][]string{
		{"--db", alt, "init"},
		{"-d", alt, "list"},
		{"list", "--db", alt},
		{"--db=" + alt, "status"},
	} {
		if code, env := runCLI(t, args...); code != 0 {
			t.Fatalf("%v: code=%d env=%v", args, code, env)
		}
	}
	// SUPERDOUTOR_DB beats the HOME default but loses to --db.
	envDB := filepath.Join(work, "env.db")
	t.Setenv("SUPERDOUTOR_DB", envDB)
	_, env := runCLI(t, "status")
	if dataOf(t, env)["db_path"] != envDB {
		t.Fatalf("env precedence: db_path=%v want %v", dataOf(t, env)["db_path"], envDB)
	}
	if _, err := os.Stat(envDB); !os.IsNotExist(err) {
		t.Fatalf("status must not create env DB either")
	}
	_, env = runCLI(t, "status", "--db", alt)
	if dataOf(t, env)["db_path"] != alt {
		t.Fatalf("flag precedence: db_path=%v want %v", dataOf(t, env)["db_path"], alt)
	}
	t.Setenv("SUPERDOUTOR_DB", "")
	if _, env = runCLI(t, "status"); dataOf(t, env)["db_path"] != filepath.Join(home, ".superdoutor", "superdoutor.db") {
		t.Fatalf("default path=%v", dataOf(t, env)["db_path"])
	}

	// --imageid deprecated alias works on create.
	runCLI(t, "--db", alt, "init")
	code, env := runCLI(t, "image", "copy", "--db", alt, "--path", func() string {
		p := filepath.Join(work, "a.png")
		_ = os.WriteFile(p, []byte("x"), 0o644)
		return p
	}(), "--model", "m1")
	if code != 0 {
		t.Fatalf("image copy alt db: %v", env)
	}
	code, env = runCLI(t, "create", "--db", alt, "--positive", "p", "--negative", "n", "--imageid", "1", "--model", "m1")
	if code != 0 {
		t.Fatalf("--imageid alias create: %v", env)
	}
}

func TestLegacyCWDDBWarning(t *testing.T) {
	_, work := setupEnv(t)
	if err := os.WriteFile(filepath.Join(work, "superdoutor.db"), []byte("legacy"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"status", "guide"} {
		code, env := runCLI(t, cmd)
		if code != 0 {
			t.Fatalf("%s: %v", cmd, env)
		}
		warns := fmt.Sprintf("%v", env["warnings"])
		if !strings.Contains(warns, "--db ./superdoutor.db") {
			t.Fatalf("%s legacy warning missing remediation: warnings=%v", cmd, env["warnings"])
		}
		if dataOf(t, env)["legacy_db_path"] == nil {
			t.Fatalf("%s legacy_db_path missing: %v", cmd, dataOf(t, env))
		}
	}
}

func TestGuideContents(t *testing.T) {
	home, _ := setupEnv(t)
	code, env := runCLI(t, "guide")
	if code != 0 {
		t.Fatalf("guide: %v", env)
	}
	d := dataOf(t, env)
	if d["cli_version"] == nil || d["schema_version"] != float64(1) {
		t.Fatalf("guide header=%v", d)
	}
	names := map[string]bool{}
	for _, v := range d["commands"].([]interface{}) {
		names[v.(map[string]interface{})["name"].(string)] = true
	}
	for _, want := range []string{"init", "status", "guide", "create", "list", "get", "generate", "image", "tui"} {
		if !names[want] {
			t.Fatalf("guide commands missing %s: %v", want, names)
		}
	}
	defaults := d["defaults"].(map[string]interface{})
	if defaults["db_path"] != filepath.Join(home, ".superdoutor", "superdoutor.db") ||
		defaults["comfyui_server"] != "http://127.0.0.1:8188" || defaults["image_dir"] == "" {
		t.Fatalf("guide defaults=%v", defaults)
	}
	if ec := d["exit_codes"].(map[string]interface{}); !strings.Contains(fmt.Sprintf("%v", ec["2"]), "validation") {
		t.Fatalf("guide exit_codes=%v", ec)
	}
	envNames := ""
	for _, v := range d["env_vars"].([]interface{}) {
		envNames += v.(map[string]interface{})["name"].(string) + " "
	}
	for _, want := range []string{"SUPERDOUTOR_DB", "SUPERDOUTOR_IMAGE_DIR", "SUPERDOUTOR_COMFYUI_SERVER"} {
		if !strings.Contains(envNames, want) {
			t.Fatalf("guide env_vars missing %s: %s", want, envNames)
		}
	}
	if len(d["workflows"].([]interface{})) == 0 {
		t.Fatalf("guide workflows empty")
	}
	if _, err := os.Stat(filepath.Join(home, ".superdoutor", "superdoutor.db")); !os.IsNotExist(err) {
		t.Fatalf("guide must not create the DB")
	}
}

// ---------------------------------------------------------------------------
// listing, model warning, null image_id, file inputs
// ---------------------------------------------------------------------------

func TestListingPagingFiltersAndNullImage(t *testing.T) {
	_, work := setupEnv(t)
	runCLI(t, "init")
	imgID := seedImage(t, work)
	p1 := seedPrompt(t, imgID, "alpha cat", "n1", "m1")
	p2 := seedPrompt(t, imgID, "beta dog", "n2", "m1")
	seedPrompt(t, imgID, "gamma cat", "n3", "other")

	code, env := runCLI(t, "list", "--limit", "2", "--offset", "0")
	d := dataOf(t, env)
	if code != 0 || d["total"] != float64(3) || d["count"] != float64(2) || d["has_more"] != true || d["limit"] != float64(2) {
		t.Fatalf("page1: code=%d data=%v", code, d)
	}
	if !anyNext(env, "--offset 2") {
		t.Fatalf("page1 next_actions=%v", nextCommands(env))
	}
	_, env = runCLI(t, "list", "--limit", "2", "--offset", "2")
	d = dataOf(t, env)
	if d["count"] != float64(1) || d["has_more"] != false {
		t.Fatalf("page2 data=%v", d)
	}
	// default limit echoed (50), never silent truncation.
	_, env = runCLI(t, "list")
	if dataOf(t, env)["limit"] != float64(50) {
		t.Fatalf("default limit=%v", dataOf(t, env)["limit"])
	}
	// filters.
	_, env = runCLI(t, "list", "--search", "cat")
	if dataOf(t, env)["total"] != float64(2) {
		t.Fatalf("search total=%v", dataOf(t, env)["total"])
	}
	_, env = runCLI(t, "list", "--model", "other")
	if dataOf(t, env)["total"] != float64(1) {
		t.Fatalf("model filter total=%v", dataOf(t, env)["total"])
	}
	_, env = runCLI(t, "list", "--image-id", fmt.Sprintf("%d", imgID))
	if dataOf(t, env)["total"] != float64(3) {
		t.Fatalf("image filter total=%v", dataOf(t, env)["total"])
	}
	_, env = runCLI(t, "list", "--image-id", "999")
	if dataOf(t, env)["total"] != float64(0) || len(dataOf(t, env)["items"].([]interface{})) != 0 {
		t.Fatalf("image filter miss=%v", dataOf(t, env))
	}
	_ = p1
	_ = p2

	// A prompt with NULL image_id (only possible via direct DB writes):
	// get must emit image_id:null and unfiltered list must include it.
	dbPath, _ := DBPath()
	db, err := OpenExisting(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO prompts (positive, negative, model, image_id) VALUES ('nullimg pos','nullimg neg','m1',NULL)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	_, env = runCLI(t, "list", "--search", "nullimg")
	items := dataOf(t, env)["items"].([]interface{})
	if len(items) != 1 {
		t.Fatalf("null-image list=%v", dataOf(t, env))
	}
	nullItem := items[0].(map[string]interface{})
	if nullItem["image_id"] != nil {
		t.Fatalf("image_id should be null, got %v", nullItem["image_id"])
	}
	_, env = runCLI(t, "list")
	if dataOf(t, env)["total"] != float64(4) {
		t.Fatalf("unfiltered total should include null-image prompt: %v", dataOf(t, env)["total"])
	}

	// image list paging shape.
	_, env = runCLI(t, "image", "list", "--limit", "1")
	d = dataOf(t, env)
	if d["total"] != float64(1) || d["count"] != float64(1) || d["has_more"] != false {
		t.Fatalf("image list=%v", d)
	}
}

func TestModelMismatchWarning(t *testing.T) {
	_, work := setupEnv(t)
	runCLI(t, "init")
	imgID := seedImage(t, work)
	code, env := runCLI(t, "create", "--positive", "p", "--negative", "n",
		"--image-id", fmt.Sprintf("%d", imgID), "--model", "different-model")
	if code != 0 {
		t.Fatalf("create: %v", env)
	}
	warns := fmt.Sprintf("%v", env["warnings"])
	if !strings.Contains(warns, "model mismatch") {
		t.Fatalf("expected model mismatch warning, got %v", env["warnings"])
	}
}

func TestFileInputsAndStdin(t *testing.T) {
	_, work := setupEnv(t)
	runCLI(t, "init")
	imgID := seedImage(t, work)
	idArg := fmt.Sprintf("%d", imgID)

	posFile := filepath.Join(work, "pos.txt")
	negFile := filepath.Join(work, "neg.txt")
	_ = os.WriteFile(posFile, []byte("file positive\n\n"), 0o644)
	_ = os.WriteFile(negFile, []byte("file negative\n"), 0o644)

	code, env := runCLI(t, "create", "--positive-file", posFile, "--negative-file", negFile,
		"--image-id", idArg, "--model", "m1")
	if code != 0 {
		t.Fatalf("file create: %v", env)
	}
	d := dataOf(t, env)
	if d["positive"] != "file positive" || d["negative"] != "file negative" {
		t.Fatalf("file create data=%v", d)
	}
	pid := int64(d["id"].(float64))

	// stdin via '-' (package stdin var replaced, restored after).
	oldStdin := stdin
	stdin = strings.NewReader("stdin negative\n")
	code, env = runCLI(t, "create", "--positive", "p2", "--negative-file", "-",
		"--image-id", idArg, "--model", "m1")
	stdin = oldStdin
	if code != 0 || dataOf(t, env)["negative"] != "stdin negative" {
		t.Fatalf("stdin create: code=%d env=%v", code, env)
	}

	// inline + file conflict names both flags.
	code, env = runCLI(t, "create", "--positive", "x", "--positive-file", posFile,
		"--negative", "n", "--image-id", idArg, "--model", "m1")
	if code != 2 || !strings.Contains(errOf(t, env)["message"].(string), "--positive-file") {
		t.Fatalf("conflict: code=%d env=%v", code, env)
	}

	// update via file.
	code, env = runCLI(t, "update", "--id", fmt.Sprintf("%d", pid), "--negative-file", negFile)
	if code != 0 || dataOf(t, env)["negative"] != "file negative" {
		t.Fatalf("update via file: code=%d env=%v", code, env)
	}
	// missing prompt file -> validation.
	code, _ = runCLI(t, "create", "--positive-file", filepath.Join(work, "missing.txt"),
		"--negative", "n", "--image-id", idArg, "--model", "m1")
	if code != 2 {
		t.Fatalf("missing prompt file exit=%d want 2", code)
	}
}

// ---------------------------------------------------------------------------
// generate against a fake ComfyUI
// ---------------------------------------------------------------------------

type fakeComfy struct {
	posts   int
	polls   int
	mode    string // complete | timeout | error
	lastPos string
}

func (f *fakeComfy) handler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/prompt":
		f.posts++
		var payload struct {
			Prompt map[string]struct {
				Inputs map[string]interface{} `json:"inputs"`
			} `json:"prompt"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if n, ok := payload.Prompt["6"]; ok {
			if s, ok := n.Inputs["text"].(string); ok {
				f.lastPos = s
			}
		}
		fmt.Fprint(w, `{"prompt_id":"queued-123"}`)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/history/"):
		f.polls++
		switch f.mode {
		case "timeout":
			fmt.Fprint(w, `{"status":{"status_str":"pending"}}`)
		case "error":
			fmt.Fprint(w, `{"status":{"status_str":"error","messages":[["execution_error",{"node_id":"6","exception_message":"boom"}]]}}`)
		default: // complete after one pending poll
			if f.polls == 1 {
				fmt.Fprint(w, `{"status":{"status_str":"pending"}}`)
			} else {
				fmt.Fprint(w, `{"queued-123":{"status":{"status_str":"success"},"outputs":{"9":{"images":[{"filename":"out.png"}]}}}}`)
			}
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func writeWorkflow(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGenerateFakeComfyUI(t *testing.T) {
	_, work := setupEnv(t)
	runCLI(t, "init")
	imgID := seedImage(t, work)
	pid := seedPrompt(t, imgID, "db positive", "db negative", "m1")

	fake := &fakeComfy{mode: "complete"}
	srv := httptest.NewServer(http.HandlerFunc(fake.handler))
	defer srv.Close()

	wf := writeWorkflow(t, work, "wf.json",
		`{"6":{"inputs":{"text":"old"}},"7":{"inputs":{"text":"oldn"}},"3":{"inputs":{}}}`)

	// Queue without --wait: structured data, history curl next action, and
	// the DB prompt text injected into node 6.
	code, env := runCLI(t, "generate", "--workflow", wf, "--prompt-id", fmt.Sprintf("%d", pid), "--server", srv.URL)
	if code != 0 {
		t.Fatalf("generate queue: %v", env)
	}
	d := dataOf(t, env)
	if d["queued_prompt_id"] != "queued-123" || d["server"] != srv.URL || d["status"] != "queued" || d["source"] != "prompt_id" {
		t.Fatalf("queue data=%v", d)
	}
	if !anyNext(env, srv.URL+"/history/queued-123") {
		t.Fatalf("queue next_actions=%v", nextCommands(env))
	}
	for _, c := range nextCommands(env) {
		if strings.Contains(c, "superdoutor generate") {
			t.Fatalf("generate next_actions must not suggest re-queueing: %v", nextCommands(env))
		}
	}
	if fake.lastPos != "db positive" {
		t.Fatalf("injected positive = %q, want DB prompt text", fake.lastPos)
	}

	// --wait completes on the second poll with outputs + view_url.
	fake.polls = 0
	code, env = runCLI(t, "generate", "--workflow", wf, "--prompt-id", fmt.Sprintf("%d", pid),
		"--server", srv.URL, "--wait", "--poll-interval", "0.01", "--timeout", "5")
	if code != 0 {
		t.Fatalf("generate --wait: %v", env)
	}
	d = dataOf(t, env)
	outs := d["outputs"].([]interface{})
	if len(outs) != 1 {
		t.Fatalf("outputs=%v", d["outputs"])
	}
	o := outs[0].(map[string]interface{})
	if o["filename"] != "out.png" || o["view_url"] != srv.URL+"/view?filename=out.png" {
		t.Fatalf("output=%v", o)
	}

	// --wait timeout: upstream_timeout, retryable, exactly one POST, history curl.
	fake.mode = "timeout"
	postsBefore := fake.posts
	code, env = runCLI(t, "generate", "--workflow", wf, "--positive", "p", "--negative", "n",
		"--server", srv.URL, "--wait", "--poll-interval", "0.02", "--timeout", "0.2")
	if code != 1 {
		t.Fatalf("wait timeout exit=%d env=%v", code, env)
	}
	e := errOf(t, env)
	if e["code"] != "upstream_timeout" || e["retryable"] != true {
		t.Fatalf("wait timeout error=%v", e)
	}
	if fake.posts-postsBefore != 1 {
		t.Fatalf("timeout must not re-queue: posts delta=%d", fake.posts-postsBefore)
	}
	if !anyNext(env, "/history/queued-123") {
		t.Fatalf("timeout next_actions=%v", nextCommands(env))
	}
	for _, c := range nextCommands(env) {
		if strings.Contains(c, "superdoutor generate") {
			t.Fatalf("timeout next_actions must not re-queue: %v", nextCommands(env))
		}
	}

	// --wait execution error: upstream with node error detail.
	fake.mode = "error"
	code, env = runCLI(t, "generate", "--workflow", wf, "--positive", "p", "--negative", "n",
		"--server", srv.URL, "--wait", "--timeout", "5")
	if code != 1 || errOf(t, env)["code"] != "upstream" {
		t.Fatalf("wait error: code=%d env=%v", code, env)
	}
	if details := errOf(t, env)["details"].(map[string]interface{}); !strings.Contains(fmt.Sprintf("%v", details["node_error"]), "boom") {
		t.Fatalf("node_error detail=%v", details)
	}
	fake.mode = "complete"

	// Missing workflow node: not_found (3) with available node ids in details.
	wfBad := writeWorkflow(t, work, "wf-bad.json", `{"3":{"inputs":{}},"4":{"inputs":{}}}`)
	code, env = runCLI(t, "generate", "--workflow", wfBad, "--positive", "p", "--negative", "n", "--server", srv.URL)
	if code != 3 || errOf(t, env)["code"] != "not_found" {
		t.Fatalf("node missing: code=%d env=%v", code, env)
	}
	details := errOf(t, env)["details"].(map[string]interface{})
	avail := fmt.Sprintf("%v", details["available_nodes"])
	if !strings.Contains(avail, "3") || !strings.Contains(avail, "4") {
		t.Fatalf("available_nodes=%v", details)
	}

	// Missing workflow file: 3. Malformed workflow: 2.
	code, env = runCLI(t, "generate", "--workflow", filepath.Join(work, "nope.json"), "--positive", "p", "--negative", "n", "--server", srv.URL)
	if code != 3 || errOf(t, env)["code"] != "not_found" {
		t.Fatalf("workflow missing: code=%d env=%v", code, env)
	}
	wfParse := writeWorkflow(t, work, "wf-parse.json", "{nope")
	code, env = runCLI(t, "generate", "--workflow", wfParse, "--positive", "p", "--negative", "n", "--server", srv.URL)
	if code != 2 || errOf(t, env)["code"] != "validation" {
		t.Fatalf("workflow parse: code=%d env=%v", code, env)
	}

	// Unreachable server: upstream, retryable, hint names resolved URL + override.
	code, env = runCLI(t, "generate", "--workflow", wf, "--positive", "p", "--negative", "n",
		"--server", "http://127.0.0.1:1", "--timeout", "2")
	if code != 1 || errOf(t, env)["code"] != "upstream" || errOf(t, env)["retryable"] != true {
		t.Fatalf("unreachable: code=%d env=%v", code, env)
	}
	hint := errOf(t, env)["hint"].(string)
	if !strings.Contains(hint, "http://127.0.0.1:1") || !strings.Contains(hint, "SUPERDOUTOR_COMFYUI_SERVER") {
		t.Fatalf("unreachable hint=%q", hint)
	}
	// Env-var server resolution echoes in data.
	t.Setenv("SUPERDOUTOR_COMFYUI_SERVER", srv.URL)
	code, env = runCLI(t, "generate", "--workflow", wf, "--positive", "p", "--negative", "n")
	if code != 0 || dataOf(t, env)["server"] != srv.URL {
		t.Fatalf("env server: code=%d env=%v", code, env)
	}
}
