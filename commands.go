package main

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
)

// dbHandle bundles an open DB with its resolved path (echoed in returns).
type dbHandle struct {
	db   *sql.DB
	path string
}

func (h *dbHandle) Close() { h.db.Close() }

// bindDBFlag binds --db and -d to the same variable.
func bindDBFlag(fs interface {
	StringVar(p *string, name string, value string, usage string)
}, target *string) {
	fs.StringVar(target, "db", "", "database path (default ~/.superdoutor/superdoutor.db)")
	fs.StringVar(target, "d", "", "database path (alias for --db)")
}

// resolvePromptInputs merges inline and file prompt inputs for create/update.
// Inline + file for the same field is a validation error naming both flags.
// File "-" reads stdin (ctx).
func resolvePromptInputs(ctx *cliContext, inlinePos, inlineNeg, posFile, negFile string) (pos, neg string, fail *Outcome) {
	if inlinePos != "" && posFile != "" {
		o := errOutcome(validationErr("use either --positive or --positive-file, not both", "pass only one of --positive / --positive-file", map[string]interface{}{"flags": []string{"--positive", "--positive-file"}}), guideNext())
		return "", "", &o
	}
	if inlineNeg != "" && negFile != "" {
		o := errOutcome(validationErr("use either --negative or --negative-file, not both", "pass only one of --negative / --negative-file", map[string]interface{}{"flags": []string{"--negative", "--negative-file"}}), guideNext())
		return "", "", &o
	}
	pos, neg = inlinePos, inlineNeg
	if posFile != "" {
		v, err := readPromptFileFrom(posFile, ctx.stdin)
		if err != nil {
			o := errOutcome(validationErr(fmt.Sprintf("failed to read positive prompt file %q: %v", posFile, err), "pass --positive <text>, or --positive-file <existing-file> ('-' reads stdin)", map[string]interface{}{"file": posFile, "field": "positive"}), guideNext())
			return "", "", &o
		}
		pos = v
	}
	if negFile != "" {
		v, err := readPromptFileFrom(negFile, ctx.stdin)
		if err != nil {
			o := errOutcome(validationErr(fmt.Sprintf("failed to read negative prompt file %q: %v", negFile, err), "pass --negative <text>, or --negative-file <existing-file> ('-' reads stdin)", map[string]interface{}{"file": negFile, "field": "negative"}), guideNext())
			return "", "", &o
		}
		neg = v
	}
	return pos, neg, nil
}

func validatePaging(command string, limit, offset int) *Outcome {
	if limit < 0 || offset < 0 {
		o := errOutcome(validationErr("invalid paging flags", "pass --limit >= 0 and --offset >= 0 (default limit 50)", map[string]interface{}{"command": command, "limit": limit, "offset": offset}), guideNext())
		return &o
	}
	return nil
}

func imageIDPtr(v int64) *int64 {
	if v <= 0 {
		return nil
	}
	return &v
}

// ---------------------------------------------------------------------------
// init
// ---------------------------------------------------------------------------

func cmdInit(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("init")
	var dbFlag string
	bindDBFlag(fs, &dbFlag)
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("init", err)
	}
	if o := checkNoArgs("init", rest); o != nil {
		return *o
	}
	path, err := ctx.resolveDB(dbFlag)
	if err != nil {
		return errOutcome(runtimeErr("io", "failed to resolve database path: "+err.Error(), "check $SUPERDOUTOR_DB or $HOME, or pass --db <path>", nil, false), guideNext())
	}
	existsBefore := false
	if _, err := os.Stat(path); err == nil {
		existsBefore = true
	} else if !os.IsNotExist(err) {
		return errOutcome(runtimeErr("io", fmt.Sprintf("cannot stat database path %s: %v", path, err), "check the path or run 'superdoutor status'", map[string]interface{}{"db_path": path}, false), statusNext())
	}
	if err := Init(path); err != nil {
		return errOutcome(runtimeErr("db", "failed to initialize database: "+err.Error(), "run 'superdoutor status' to verify the resolved path", map[string]interface{}{"db_path": path}, false), statusNext())
	}
	dir, derr := imageDir(path)
	if derr != nil {
		return errOutcome(runtimeErr("io", "failed to resolve image dir: "+derr.Error(), "", map[string]interface{}{"db_path": path}, false), guideNext())
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return errOutcome(runtimeErr("io", "failed to create image dir: "+err.Error(), "", map[string]interface{}{"image_dir": dir}, false), guideNext())
	}
	return Outcome{
		Data: map[string]interface{}{
			"db_path": path, "db_exists": existsBefore, "db_created": !existsBefore,
			"image_dir": dir, "schema_version": schemaVersion,
		},
		NextActions: []NextAction{
			{Command: "superdoutor status", Why: "verify the resolved database and image directories"},
			imageCopyExample(),
		},
	}
}

// ---------------------------------------------------------------------------
// status (stat/read-only only; never creates the DB)
// ---------------------------------------------------------------------------

func cmdStatus(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("status")
	var dbFlag string
	bindDBFlag(fs, &dbFlag)
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("status", err)
	}
	if o := checkNoArgs("status", rest); o != nil {
		return *o
	}
	path, err := ctx.resolveDB(dbFlag)
	if err != nil {
		return errOutcome(runtimeErr("io", "failed to resolve database path: "+err.Error(), "check $SUPERDOUTOR_DB or $HOME, or pass --db <path>", nil, false), guideNext())
	}
	dir, _ := imageDir(path)
	dbExists := false
	if _, err := os.Stat(path); err == nil {
		dbExists = true
	}
	imgExists := false
	if dir != "" {
		if _, err := os.Stat(dir); err == nil {
			imgExists = true
		}
	}
	promptsCount, imagesCount := 0, 0
	initialized := false
	if dbExists {
		if rodb, rerr := openReadOnly(path); rerr == nil {
			// Count each table independently: a legacy DB may lack the
			// images table (init migrates it) while prompts are readable.
			pc, perr := countRows(rodb, "prompts")
			ic, ierr := countRows(rodb, "images")
			rodb.Close()
			if perr == nil {
				promptsCount = pc
			}
			if ierr == nil {
				imagesCount = ic
			}
			// Fully initialized only when the whole schema is readable;
			// status never mutates the file to get there.
			initialized = perr == nil && ierr == nil
		}
	}
	server := resolveServer("", "")
	data := map[string]interface{}{
		"db_path": path, "db_exists": dbExists, "initialized": initialized,
		"image_dir": dir, "image_dir_exists": imgExists,
		"prompts_count": promptsCount, "images_count": imagesCount,
		"schema_version": schemaVersion,
		"defaults": map[string]interface{}{
			"db_path": path, "image_dir": dir, "comfyui_server": server, "schema_version": schemaVersion,
		},
		"comfyui_server": server,
	}
	var warnings []string
	if legacy := legacyDBPath(path); legacy != "" {
		data["legacy_db_path"] = legacy
		warnings = append(warnings, legacyWarning(legacy, path))
	}
	var actions []NextAction
	switch {
	case !initialized:
		actions = []NextAction{
			{Command: "superdoutor init", Why: "create and initialize the database"},
			{Command: "superdoutor guide", Why: "read the CLI contract and workflow"},
		}
	case promptsCount == 0 && imagesCount == 0:
		actions = []NextAction{imageCopyExample(), createExample()}
	case promptsCount == 0:
		actions = []NextAction{createExample(), {Command: "superdoutor list", Why: "list prompts"}}
	default:
		actions = []NextAction{{Command: "superdoutor list", Why: "list prompts and take an id for get/generate"}}
	}
	return Outcome{Data: data, Warnings: warnings, NextActions: actions}
}

// ---------------------------------------------------------------------------
// guide
// ---------------------------------------------------------------------------

func cmdGuide(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("guide")
	var dbFlag string
	bindDBFlag(fs, &dbFlag)
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("guide", err)
	}
	if o := checkNoArgs("guide", rest); o != nil {
		return *o
	}
	path, err := ctx.resolveDB(dbFlag)
	if err != nil {
		return errOutcome(runtimeErr("io", "failed to resolve database path: "+err.Error(), "check $SUPERDOUTOR_DB or $HOME, or pass --db <path>", nil, false), guideNext())
	}
	dir, _ := imageDir(path)
	server := resolveServer("", "")
	commands := make([]map[string]interface{}, 0, len(commandSpecs))
	for _, spec := range commandSpecs {
		commands = append(commands, map[string]interface{}{
			"name": spec.Name, "usage": spec.Usage, "description": spec.Description,
			"flags": flagHelpList(spec), "examples": spec.Examples,
		})
	}
	data := map[string]interface{}{
		"cli_version":    currentVersion(),
		"schema_version": schemaVersion,
		"commands":       commands,
		"workflows": []map[string]interface{}{{
			"name":        "comfyui-api-workflow",
			"description": "ComfyUI workflow JSON in API format. superdoutor sets inputs.text on the --pos-node (default 6) and --neg-node (default 7) nodes, then POSTs {\"prompt\":<workflow>,\"client_id\":<id>} to <server>/prompt.",
			"usage":       "superdoutor generate --workflow workflow.json --prompt-id <id> --wait",
			"pos_node":    "6", "neg_node": "7",
			"notes": []string{
				"node ids are the string keys of the workflow JSON object; pick ids whose node has an inputs object",
				"with --wait, completion is polled at <server>/history/<queued_prompt_id>; never re-run generate to check status",
			},
		}},
		"env_vars": []map[string]interface{}{
			{"name": "SUPERDOUTOR_DB", "description": "database path override (flag --db > this env > ~/.superdoutor/superdoutor.db)"},
			{"name": "SUPERDOUTOR_IMAGE_DIR", "description": "image directory override (default <db-dir>/img)"},
			{"name": "SUPERDOUTOR_COMFYUI_SERVER", "description": "ComfyUI server URL override (flag --server > this env > http://127.0.0.1:8188)"},
		},
		"defaults": map[string]interface{}{
			"db_path": path, "image_dir": dir, "comfyui_server": server, "schema_version": schemaVersion,
		},
		"exit_codes": map[string]interface{}{
			"0": "success", "1": "runtime error (io/db/upstream/not_initialized)", "2": "usage/validation error", "3": "not found",
		},
		"aliases": map[string]interface{}{
			"--imageid": "--image-id (deprecated alias, bound to the same flag)",
			"run":       "generate", "browse": "tui", "-d": "--db",
		},
		"envelope": map[string]interface{}{
			"success": "one JSON object on stdout: {ok:true, command, schema_version, data, warnings[], next_actions[]}",
			"failure": "one JSON object on stderr: {ok:false, command, schema_version, error:{code,message,hint,retryable,details?}, next_actions[]}",
		},
		"workflow_steps": []string{
			"superdoutor init",
			"superdoutor image copy --path <image-file> --model <model>",
			"superdoutor create --image-id <id> --model <model> --positive <p> --negative <n>",
			"superdoutor list --limit 10",
			"superdoutor get --id <id>",
			"superdoutor generate --workflow <workflow.json> --prompt-id <id> --wait",
			"superdoutor image copy --path <generated-file> --model <model>",
		},
	}
	var warnings []string
	if legacy := legacyDBPath(path); legacy != "" {
		data["legacy_db_path"] = legacy
		warnings = append(warnings, legacyWarning(legacy, path))
	}
	return Outcome{Data: data, Warnings: warnings, NextActions: statusNext()}
}

// ---------------------------------------------------------------------------
// create / get / update / delete / list
// ---------------------------------------------------------------------------

func cmdCreate(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("create")
	positive := fs.String("positive", "", "positive prompt text (or --positive-file)")
	negative := fs.String("negative", "", "negative prompt text (or --negative-file)")
	positiveFile := fs.String("positive-file", "", "positive prompt file, or '-' for stdin")
	negativeFile := fs.String("negative-file", "", "negative prompt file, or '-' for stdin")
	var imageID int64
	fs.Int64Var(&imageID, "image-id", 0, "image id to link a duplet to (required)")
	fs.Int64Var(&imageID, "imageid", 0, "deprecated alias for --image-id")
	var model string
	fs.StringVar(&model, "model", "", "model name used to generate (required)")
	fs.StringVar(&model, "m", "", "model name (alias for --model)")
	var dbFlag string
	bindDBFlag(fs, &dbFlag)
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("create", err)
	}
	if o := checkNoArgs("create", rest); o != nil {
		return *o
	}
	effPos, effNeg, fail := resolvePromptInputs(ctx, *positive, *negative, *positiveFile, *negativeFile)
	if fail != nil {
		return *fail
	}
	if strings.TrimSpace(effPos) == "" || strings.TrimSpace(effNeg) == "" {
		return errOutcome(validationErr("provide positive and negative prompts", "pass --positive/--negative, or the matching --positive-file/--negative-file flags", nil), guideNext())
	}
	if imageID <= 0 {
		return errOutcome(validationErr("--image-id is required", "run 'superdoutor image copy' first, then pass its returned id as --image-id", map[string]interface{}{"flag": "--image-id"}),
			[]NextAction{imageCopyExample(), {Command: "superdoutor image list", Why: "list existing image ids"}})
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return errOutcome(validationErr("--model is required (always explicit on create)", "pass --model <model>", map[string]interface{}{"flag": "--model"}), guideNext())
	}
	h, failOpen := ctx.openExistingDB(dbFlag)
	if failOpen != nil {
		return *failOpen
	}
	defer h.Close()
	p, err := Create(h.db, effPos, effNeg, model, imageID)
	if err != nil {
		ei := toErrorInfo(err)
		var actions []NextAction
		if ei.Code == "not_found" {
			actions = []NextAction{imageCopyExample(), {Command: "superdoutor image list", Why: "list existing image ids"}}
		} else {
			actions = nextActionsForError(ei)
		}
		return errOutcome(ei, actions)
	}
	warnings := []string{}
	if img, gerr := GetImage(h.db, imageID); gerr == nil && img.Model != model {
		warnings = append(warnings, fmt.Sprintf("model mismatch: prompt model %q != image model %q (linked image #%d)", model, img.Model, imageID))
	}
	data := promptDataMap(p, h.path)
	return Outcome{
		Data: data, Warnings: warnings,
		NextActions: []NextAction{
			{Command: fmt.Sprintf("superdoutor get --id %d", p.ID), Why: "verify the stored duplet"},
			{Command: fmt.Sprintf("superdoutor generate --prompt-id %d", p.ID), Why: "queue a generation for the duplet"},
		},
	}
}

func cmdList(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("list")
	limit := fs.Int("limit", 50, "max items per page (default 50)")
	offset := fs.Int("offset", 0, "items to skip for paging")
	search := fs.String("search", "", "substring match on positive or negative text")
	var model string
	fs.StringVar(&model, "model", "", "filter by stored model")
	fs.StringVar(&model, "m", "", "filter by stored model (alias)")
	var imageID int64
	fs.Int64Var(&imageID, "image-id", 0, "filter by linked image id")
	fs.Int64Var(&imageID, "imageid", 0, "deprecated alias for --image-id")
	var dbFlag string
	bindDBFlag(fs, &dbFlag)
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("list", err)
	}
	if o := checkNoArgs("list", rest); o != nil {
		return *o
	}
	if o := validatePaging("list", *limit, *offset); o != nil {
		return *o
	}
	if imageID < 0 {
		return errOutcome(validationErr("--image-id must be positive", "pass --image-id <id from 'superdoutor image list'>", nil), guideNext())
	}
	h, failOpen := ctx.openExistingDB(dbFlag)
	if failOpen != nil {
		return *failOpen
	}
	defer h.Close()
	items, total, err := ListPrompts(h.db, ListOptions{Limit: *limit, Offset: *offset, Search: *search, Model: model, ImageID: imageIDPtr(imageID)})
	if err != nil {
		return outcomeFromErr(err, statusNext())
	}
	data := listPage(items, total, *limit, *offset)
	data["db_path"] = h.path
	count := len(items)
	hasMore := *offset+count < total
	var actions []NextAction
	switch {
	case hasMore && count > 0:
		actions = []NextAction{
			{Command: listNextCommand(*limit, *offset+count, *search, model, imageID, false), Why: "fetch the next page"},
			{Command: fmt.Sprintf("superdoutor get --id %d", items[0].ID), Why: "read a prompt from this page"},
		}
	case total == 0:
		actions = []NextAction{imageCopyExample(), createExample()}
	case count > 0:
		actions = []NextAction{{Command: fmt.Sprintf("superdoutor get --id %d", items[0].ID), Why: "read the full prompt"}}
	default: // offset beyond the end, total > 0
		actions = []NextAction{{Command: listNextCommand(*limit, 0, *search, model, imageID, false), Why: "restart paging from the first page"}}
	}
	return Outcome{Data: data, NextActions: actions}
}

func cmdGet(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("get")
	id := fs.Int64("id", 0, "prompt id (required)")
	var dbFlag string
	bindDBFlag(fs, &dbFlag)
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("get", err)
	}
	if o := checkNoArgs("get", rest); o != nil {
		return *o
	}
	if *id <= 0 {
		return errOutcome(validationErr("--id is required", "pass a prompt id from 'superdoutor list'", map[string]interface{}{"flag": "--id"}),
			[]NextAction{{Command: "superdoutor list", Why: "list prompts and take an id"}})
	}
	h, failOpen := ctx.openExistingDB(dbFlag)
	if failOpen != nil {
		return *failOpen
	}
	defer h.Close()
	p, err := Get(h.db, *id)
	if err != nil {
		return outcomeFromErr(err, []NextAction{{Command: "superdoutor list", Why: "list prompts and take a valid id"}})
	}
	return Outcome{Data: promptDataMap(p, h.path), NextActions: getNext(*id)}
}

func cmdUpdate(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("update")
	id := fs.Int64("id", 0, "prompt id (required)")
	positive := fs.String("positive", "", "new positive prompt")
	negative := fs.String("negative", "", "new negative prompt")
	positiveFile := fs.String("positive-file", "", "positive prompt file, or '-' for stdin")
	negativeFile := fs.String("negative-file", "", "negative prompt file, or '-' for stdin")
	var dbFlag string
	bindDBFlag(fs, &dbFlag)
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("update", err)
	}
	if o := checkNoArgs("update", rest); o != nil {
		return *o
	}
	if *id <= 0 {
		return errOutcome(validationErr("--id is required", "pass a prompt id from 'superdoutor list'", map[string]interface{}{"flag": "--id"}),
			[]NextAction{{Command: "superdoutor list", Why: "list prompts and take an id"}})
	}
	if *positive == "" && *negative == "" && *positiveFile == "" && *negativeFile == "" {
		return errOutcome(validationErr("provide at least one of --positive/--negative (or --positive-file/--negative-file)", "pass --positive/--negative or the matching --*-file flags", nil), guideNext())
	}
	effPos, effNeg, fail := resolvePromptInputs(ctx, *positive, *negative, *positiveFile, *negativeFile)
	if fail != nil {
		return *fail
	}
	h, failOpen := ctx.openExistingDB(dbFlag)
	if failOpen != nil {
		return *failOpen
	}
	defer h.Close()
	p, err := Update(h.db, *id, effPos, effNeg)
	if err != nil {
		return outcomeFromErr(err, []NextAction{{Command: "superdoutor list", Why: "list prompts and take a valid id"}})
	}
	return Outcome{Data: promptDataMap(p, h.path), NextActions: []NextAction{{Command: fmt.Sprintf("superdoutor get --id %d", *id), Why: "verify the updated prompt"}}}
}

func cmdDelete(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("delete")
	id := fs.Int64("id", 0, "prompt id (required)")
	var dbFlag string
	bindDBFlag(fs, &dbFlag)
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("delete", err)
	}
	if o := checkNoArgs("delete", rest); o != nil {
		return *o
	}
	if *id <= 0 {
		return errOutcome(validationErr("--id is required", "pass a prompt id from 'superdoutor list'", map[string]interface{}{"flag": "--id"}),
			[]NextAction{{Command: "superdoutor list", Why: "list prompts and take an id"}})
	}
	h, failOpen := ctx.openExistingDB(dbFlag)
	if failOpen != nil {
		return *failOpen
	}
	defer h.Close()
	p, err := Delete(h.db, *id)
	if err != nil {
		return outcomeFromErr(err, []NextAction{{Command: "superdoutor list", Why: "list prompts and take a valid id"}})
	}
	data := map[string]interface{}{
		"id": *id, "deleted": true, "prompt": PromptDTOFrom(p), "db_path": h.path,
	}
	return Outcome{Data: data, NextActions: []NextAction{{Command: "superdoutor list", Why: "list remaining prompts"}}}
}
