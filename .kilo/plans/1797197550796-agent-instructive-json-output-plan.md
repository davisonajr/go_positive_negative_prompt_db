# Agent-Instructive JSON Output — Implementation Plan

## Goal

Make `superdoutor` a CLI whose every return is machine-readable and instructive for an
AI agent: one JSON envelope on stdout/stderr, full untruncated data, resolved-environment
echoes (DB path, image dir, server), and literal `next_actions` an agent can execute
without inferring the workflow from prose. No human text output remains.

## Locked Decisions (from planning interview)

1. **JSON by default, JSON only** — no `--json` opt-in dance, no `--format text` branch.
2. **Fix prerequisites, not just formatting** — flag parsing, DB path, help text, exit
   handling are unified as part of this work (see Current State for why JSON over the
   current contradictions would be untrustworthy).
3. **Envelope with `next_actions`** on both success and failure.
4. **TUI kept but guarded** — fails fast with a structured error when not a TTY,
   pointing to `list`/`get`. No TUI feature work.
5. **Discovery surface** — per-command help, `--version`, new `guide` + `status`
   commands, and rewritten README + AGENTS.md.
6. **Canonical DB path: `/home/{user}/.superdoutor/superdoutor.db`** (resolved via
   `os.UserHomeDir()`, never hardcoded) for everything: default `--db`, `init`,
   `image copy/list`, `generate --prompt-id`. Precedence: `--db` flag >
   `SUPERDOUTOR_DB` env > `~/.superdoutor/superdoutor.db`.
7. **Exit codes**: `0` ok · `2` usage/validation · `3` not-found ·
   `1` other runtime (IO/SQLite/ComfyUI), mirrored by a machine `error.code` string
   and `retryable` flag.
8. **`--model` always explicit on `create` and `image copy`**; `devMode()` magic deleted.
9. **Prompt file input**: `--positive-file` / `--negative-file` (`-` = stdin) on
   `create`/`update`, mutually exclusive with inline flags.
10. **`generate` follow-through**: structured queue return + optional `--wait` polling
    of ComfyUI `/history/{prompt_id}` until complete/error/timeout.
11. **Bounded listing**: `--limit`/`--offset` + `--search`/`--model`/`--image-id`
    filters, with `total`/`count`/`has_more` in the return.
12. **ComfyUI server resolution**: `--server` flag > `SUPERDOUTOR_COMFYUI_SERVER`
    env > `http://127.0.0.1:8188`. Resolved server echoed in returns.

## Current State (evidence)

- All returns are prose/tables on stdout: `created prompt #%d (model: %s, image: #%d)`
  (main.go:125), `image #%d saved as %s` (image.go:151), fixed-width `list` truncating
  prompts to 30 chars (main.go:145-149, byte-slicing `truncate` main.go:345-350 also
  corrupts UTF-8). IDs required by the next command must be regex-parsed from sentences.
- `get` omits `model` entirely and omits `image_id` when NULL instead of `null`
  (main.go:173-176). `update` returns only the id (main.go:205). `delete` returns only
  the id, no snapshot of what was deleted (main.go:228).
- DB path split-brain: `DBPath()` = CWD/`superdoutor.db` (db.go:51-57), images in
  `~/.superdoutor/img` (image.go:12-18), `usage()` claims `~/.superdoutor/` and a
  default of `/superdoutor.db` (main.go:356,369). Running from another directory
  silently opens a fresh empty DB; pages of agent confusion follow.
- Flag handling inconsistent: manual `splitDB` for some commands (main.go:59-74),
  `flag.ExitOnError` FlagSets for others (bypasses main's error path, exits 2 with
  library output, and `fs.Parse` error returns below are unreachable). Short flags
  documented in `usage()` (`-m/-s/-c/-p/-n`, main.go:370-374) are not implemented by
  any command. Flag-name styles mix (`--imageid`, `--prompt-id`, `--pos-node`).
- `devMode()` keys requiredness off the binary name `main` (main.go:76-78,112-114);
  `image copy --model` defaults to `'user'` (image.go:112); prompt model and linked
  image model are stored independently and can silently disagree.
- Errors: all `fmt.Fprintln(os.Stderr, "error:", err)` + exit 1 (main.go:52-55), no
  code/hint. `prompt %d not found` (db.go:164) doesn't suggest `list`;
  `image %d not found` from `Create` (db.go:250-251) doesn't say "run image copy first";
  missing workflow node (main.go:288,297) doesn't list available nodes; ComfyUI
  non-200 dumps the raw body (main.go:326-329); HTTP client has no timeout (main.go:319).
- `openDB` auto-creates file + schema on *every* command (db.go:224-241), so `list`
  on an uninitialized DB silently succeeds with an empty result, masking the real error.
- `usage()` goes to stderr even for `--help`/`help` (main.go:44-45,352); no `--version`,
  no per-command help. Unknown `--db` position (before subcommand) is an unknown command.
- `generate` queues and prints `Prompt ID: %s` only (main.go:336-340); no completion
  check, no output filenames, default server hardcoded LAN IP (main.go:238).
- `superdoutor.db` and the `superdoutor` binary are present in the repo root — legacy
  CWD-DB data exists and must not be silently abandoned or auto-moved (see Migration).
- Zero tests in the repo. Structs have no JSON tags; `sql.NullInt64` marshals as
  `{Int64,Valid}` (db.go:31-48) — needs DTOs.

## Contract Specification

### Envelope (every command, stdout on success / stderr on failure, one JSON value)

```json
{ "ok": true, "command": "create", "schema_version": 1,
  "data": { "...command-specific, full untruncated..." },
  "warnings": [],
  "next_actions": [ { "command": "superdoutor get --id 7", "why": "verify the stored duplet" } ] }
```

```json
{ "ok": false, "command": "create", "schema_version": 1,
  "error": { "code": "not_found", "message": "image 99 not found",
             "hint": "run 'superdoutor image copy --path <file> --model <m>' first, or pass an id from 'superdoutor image list'",
             "retryable": false },
  "next_actions": [ { "command": "superdoutor image list", "why": "list existing image ids" } ] }
```

Rules: `data`/`warnings`/`next_actions` always present on success (empty list, not
omitted) so agents can rely on shape; `error.hint` always present on failure;
`next_actions[].command` must be copy-paste runnable with real values substituted;
never suggest re-running a non-idempotent command (`generate` without `--wait` must
point at the history URL, not at re-queueing).

### Exit codes

| Code | Class | `error.code` examples |
|---|---|---|
| 0 | success | — |
| 2 | usage/validation | `validation` (missing/invalid flag, bad file input, workflow parse error) |
| 3 | not-found | `not_found` (prompt, image, workflow file, workflow node) |
| 1 | runtime | `not_initialized`, `io`, `db`, `upstream` (ComfyUI/network, `retryable:true` for network/5xx) |

### Per-command `data` and `next_actions`

| Command | `data` | Canonical `next_actions` |
|---|---|---|
| `init` | `db_path`, `db_created`/`db_exists`, `image_dir` | `status` (verify), `image copy` example |
| `status` | `db_path`, `db_exists`, `initialized`, `image_dir`, `image_dir_exists`, `prompts_count`, `images_count`, `schema_version`, resolved defaults | `init` if uninitialized; else workflow step for empty tables |
| `guide` | `cli_version`, `schema_version`, `commands[]` (name/usage/flags/examples), `workflows[]`, `env_vars[]`, `defaults{db_path,image_dir,comfyui_server}`, `exit_codes` | `status` |
| `--help` / `<cmd> --help` / `help [cmd]` | help object for that command (stdout, exit 0) | `guide` |
| `--version` / `version` | `version` (ldflags `-X main.version=…`, else `dev`) | `guide` |
| `image copy` | full image: `id`, `path` (stored name), `full_path`, `model`, `created_at`, `bytes` | `create --imageid <id> --model <model> …` (actual values) |
| `image list` | `items[]`, `total`, `count`, `limit`, `offset`, `has_more` | next page if `has_more`; else `image copy` example |
| `list` | `items[]` (full prompts incl. `model`, `image_id`), `total`, `count`, `limit`, `offset`, `has_more` | page if `has_more`; `get --id`; if empty: `image copy` → `create` flow |
| `get` | full prompt, `image_id: null` when unset | `generate --prompt-id <id>`, `update --id <id>` |
| `create` | full created prompt; `warning` (in `warnings[]`) if `--model` != linked image's model | `get --id <new>`, `generate --prompt-id <new>` |
| `update` | full updated prompt | `get --id` |
| `delete` | `{id, deleted:true, prompt:<pre-delete snapshot>}` | `list` |
| `generate` | `queued_prompt_id`, `server` (resolved), `workflow`, `pos_node`, `neg_node`, `source` (`prompt_id` \| `inline`), `status`; with `--wait`: `outputs[{filename,view_url}]` or timeout state | without `--wait`: `curl -s <server>/history/<queued_id>`; with `--wait` timeout: same curl, never re-queue |

Empty `list`/`image list` is success (`ok:true`, `items:[]`) with the creation flow in
`next_actions` — distinguishable from failure, no more bare "no prompts found" prose.

### Error hints (each must name the executable fix + a `next_actions` entry)

- missing `--imageid` → "run `image copy` first, then pass its returned `id`"; next: `image copy` example, `image list`.
- image/prompt not found → `list`/`image list` (with `--search` suggestion).
- workflow node missing → list available node ids (those with `inputs`) in `error.details`.
- workflow file missing → exit 3; parse failure → exit 2 with JSON error detail.
- DB file absent (non-`init`/`status`/`guide` commands) → `not_initialized`, exit 1,
  next: `init`. `status`/`guide` never create the DB (stat-only).
- ComfyUI unreachable/non-200 → `upstream`, exit 1, message includes resolved server URL
  and how to override (`--server` / `SUPERDOUTOR_COMFYUI_SERVER`); retryable on network/5xx.
- `--wait` timeout → success-shaped `data.status:"timeout"` is wrong; use error envelope
  code `upstream_timeout`, `retryable:true`, next_action = history curl. (Duplicate
  generation must never be the suggested recovery.)

### Help/version/guide semantics

`--help`, `help`, `<cmd> --help`, `<cmd> -h` → JSON help for that command on **stdout**,
exit 0 (fixes today's stderr+exit-1). No args → error envelope `validation`, exit 2,
next_action `guide`. Unknown command → error envelope exit 2 listing valid commands in
`error.details` + next_action `guide`. Per-command help is generated from the same flag
definitions the parser uses (single source of truth — no more hand-maintained `usage()`).

## Implementation Tasks (ordered)

### Phase 0 — Testable core refactor (no behavior change yet)

1. `main.go`: extract `run(args []string, stdout, stderr io.Writer) int`; `main()` =
   `os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))`. Replace every
   `flag.ExitOnError` with `ContinueOnError` + `fs.SetOutput(io.Discard)`, converting
   parse failures into the validation error type (Phase 1). Direct `fmt.Print*` calls
   move behind the injected writers.
2. New `output.go`: envelope DTOs, `writeOK`/`writeError`, error type
   `{code, message, hint, retryable, details, exitCode}`, prompt/image JSON DTOs
   (snake_case, `image_id` as `*int64`), shared `nextActions` builders.

### Phase 1 — Path & flag prerequisites

3. `db.go` `DBPath()`: `--db` > `SUPERDOUTOR_DB` > `~/.superdoutor/superdoutor.db`
   (keep signature-compatible resolver returning the resolved path; every return
   echoes it in `data` or `guide`/`status`). `imageDir` = `<db dir>/img`, overridable
   via `SUPERDOUTOR_IMAGE_DIR`; deprecate hardcoded `defaultImageDir()` home logic
   (same result at the canonical default).
4. Unified flag parsing helper used by *all* commands: canonical long flags, both
   `-flag`/`--flag` forms (std lib), short aliases only where documented and actually
   bound to the same variable (`-d` for `--db`); accept `--db`/`-d`/`--help`/`--version`
   before the subcommand (strip in dispatch). Canonicalize `--imageid` → `--image-id`
   with `--imageid` kept as a deprecated alias bound to the same var; document the
   alias table in `guide`. Unknown flags/args are errors, never silently ignored
   (fixes `list`/`init` discarding args today).
5. Remove `devMode()`; `--model` required (non-empty after trim) on `create` and
   `image copy`. Server resolution flag > env > `http://127.0.0.1:8188`.
6. `openDB` split: `openExisting` (fails `not_initialized` if file absent; still runs
   `ensureSchema` migrations when present) for read/write commands; `init` keeps
   create-if-absent. `status` uses stat + counts only, never opens with create.

### Phase 2 — Per-command returns & hints

7. Rewrite each handler's return per the contract table above: full objects, `data.db_path`-style
   echoes where useful, deleted-prompt snapshot, model-mismatch warning on `create`,
   image `bytes`/`full_path` on copy, node-id listing on workflow-node errors.
8. Delete all human-format code paths (`"created prompt #%d…"`, tables, `truncate`
   uses outside the TUI — apply a rune-aware truncate only if the TUI guard touches it).

### Phase 3 — Listing & input

9. `db.go`: `ListPrompts(db, {limit,offset,search,model,imageID})` + total-count query
   (`SELECT … WHERE positive LIKE ? OR negative LIKE ?` for search; parameterized,
   no string-built SQL beyond the existing column-existence helper). Same shape for
   `ListImages`. Default limit 50, `has_more` from `offset+count < total`.
10. `--positive-file`/`--negative-file` (path or `-` for stdin, read fully) on
    `create`/`update`; inline + file together = validation error naming both flags.

### Phase 4 — Generate follow-through

11. Queue POST with a timeout client (default 30s, `--timeout`); structured return per
    contract. `--wait` polls `GET /history/{prompt_id}` every `--poll-interval`
    (default 2s) up to `--timeout`, extracting output filenames (`outputs.*[].images[].filename`)
    and building `view_url` = `<server>/view?filename=<…>`; ComfyUI `status.status_str == "error"`
    → `upstream` error envelope with the node error detail when present.

### Phase 5 — Discovery commands & TUI guard

12. `guide` (static contract assembled from the command/flag registry) and `status`
    (live, stat-only, no network probe) per contract above. `--version` via
    `-ldflags "-X main.version=…"`, default `dev`.
13. TUI: in `cmdTUI`, if stdout or stdin is not a terminal, return the structured
    `validation` error **before** opening the DB: hint `list`/`get` JSON commands.
    No other TUI changes.

### Phase 6 — Docs

14. Rewrite `README.md`: agent-first contract (envelope, exit codes, env vars,
    canonical paths), canonical workflow (`init → image copy → create → list/get →
    generate [--wait] → image copy result`), and legacy-DB migration note.
    Add `AGENTS.md` with the same contract + "always parse JSON, follow
    `next_actions`, never call `tui` non-interactively, never re-run `generate`
    to check status" rules for coding agents working in this repo.

## Migration Notes

- **Output break (intended)**: all prose/table parsing by existing scripts/agents
  breaks; that is the point of the JSON-only decision. No transitional `--format text`.
- **DB location break**: existing `./superdoutor.db` (incl. the one in this repo root)
  is *not* auto-moved or copied. `status`/`guide` detect a legacy `./superdoutor.db`
  in CWD that differs from the resolved path and warn with the exact remediation
  (`--db ./superdoutor.db` to keep using it, or `mv` it to the resolved path).
  Schema itself is unchanged; `ensureSchema` migrations keep working on old files.
- **`--model` now always required**, `image copy/seed` flows and any saved command
  snippets in docs/history need the flag added. `--imageid` alias kept to soften flags.
- ComfyUI LAN default removed: existing setups must set
  `SUPERDOUTOR_COMFYUI_SERVER=http://192.168.100.2:8188` (or `--server`) once —
  `guide` shows how; unreachable-server errors name the resolved URL.

## Validation

New Go tests (repo currently has none), table-driven where possible:

1. `go vet ./...` clean; `go build ./...`.
2. Envelope contract tests per command against a temp `HOME` + temp DB
   (`t.Setenv("HOME", tmp)`, `SUPERDOUTOR_DB` unset): parse stdout as JSON, assert
   `ok`/`command`/`schema_version`, full untruncated prompt text, `image_id:null`,
   `next_actions` commands well-formed, stderr parses as error envelope on failure.
3. Exit-code tests via `run(...)`: validation=2, not-found=3, not-initialized=1,
   success=0, `--help`=0 with JSON on stdout, unknown command=2, non-TTY `tui`=2
   with `list` hint (run with piped writers — inherent in tests).
4. Flag tests: `--db` before subcommand, `-d` alias, `--imageid` alias,
   unknown flag rejected, inline+file prompt conflict, `-` stdin file input.
5. Path tests: resolution precedence flag > env > `~/.superdoutor/…`; `status` on
   fresh HOME reports `initialized:false` and creates **no** file; legacy-CWD-DB
   warning appears when `./superdoutor.db` exists.
6. Listing tests: limit/offset paging totals & `has_more`, `--search`/`--model`/
   `--image-id` filters, default limit echoed (never silent truncation).
7. Generate tests with `httptest` fake ComfyUI: queue success → structured data;
   node-missing error lists node ids; `--wait` polls scripted `/history` responses
   to completion (assert `outputs` + `view_url`) and to timeout (assert
   `upstream_timeout`, retryable, history-curl next action, no second POST).
8. End-to-end smoke (fresh temp HOME): `status` → `init` → `image copy` (dummy file)
   → `create` (prompt via `--*-file`) → `list --limit 1` → `get` → `update` →
   `generate --wait` against fake server → `delete` → each error path above.
   Confirm no DB file appears in CWD at any step.

## Out of Scope

- TUI features beyond the non-TTY guard; removing TUI deps.
- Schema changes, image deletion/cascade, BLOB storage, thumbnails.
- Downloading ComfyUI output files into `image copy` automatically (returns carry
  `view_url` so the agent can fetch + `image copy` explicitly).
- A `generate status` subcommand (polling lives in `--wait` + documented history curl).
- Human-readable `--format text` mode (rejected in decision 1).

## Assumptions to Confirm at Review

- `--help` returns the JSON help object (consistent with JSON-only) rather than text.
- `image_dir` derives from the resolved DB directory (`<dbdir>/img`) with
  `SUPERDOUTOR_IMAGE_DIR` override, instead of always being `~/.superdoutor/img`.
- Default list limit is 50.
- `status` counts via read-only open when the DB exists; it must not mutate schema.
