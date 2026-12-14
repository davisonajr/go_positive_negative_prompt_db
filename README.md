# superdoutor

Manage positive/negative prompt duplets in sqlite, linked to copied images,
and queue ComfyUI generations from them. Built to be driven by AI agents:
**every command returns exactly one JSON envelope** — no prose, no tables,
no truncation.

## Agent contract (read this first)

### Envelope

Success (stdout, exit 0):

```json
{ "ok": true, "command": "create", "schema_version": 1,
  "data": { "...command-specific, full untruncated data..." },
  "warnings": [],
  "next_actions": [ { "command": "superdoutor get --id 7", "why": "verify the stored duplet" } ] }
```

Failure (stderr, non-zero exit):

```json
{ "ok": false, "command": "create", "schema_version": 1,
  "error": { "code": "not_found", "message": "image 99 not found",
             "hint": "run 'superdoutor image copy --path <file> --model <m>' first, or pass an id from 'superdoutor image list'",
             "retryable": false },
  "next_actions": [ { "command": "superdoutor image list", "why": "list existing image ids" } ] }
```

Rules for agents:

- Always parse stdout (success) / stderr (failure) as JSON; never regex prose.
- `data`/`warnings`/`next_actions` are always present on success (empty list, never null/omitted). `error.hint` is always present on failure.
- Follow `next_actions`: every `command` is copy-paste runnable with real values substituted. Never re-run `generate` to check status — use the history URL in `next_actions`.
- Never call `tui` non-interactively (it fails fast with a structured error when not a TTY); use `list`/`get`.

### Exit codes

| Code | Class | `error.code` examples |
|---|---|---|
| 0 | success | — |
| 2 | usage/validation | `validation` |
| 3 | not-found | `not_found` (prompt, image, workflow file/node) |
| 1 | runtime | `not_initialized`, `io`, `db`, `upstream` (ComfyUI/network, `retryable:true` on network/5xx), `upstream_timeout` (`--wait`) |

### Canonical paths and resolution

- DB path: `--db` flag > `SUPERDOUTOR_DB` env > `~/.superdoutor/superdoutor.db` (resolved via the OS home dir, never hardcoded, never CWD-relative by default). Every DB-touching return echoes the resolved `db_path`.
- Image dir: `SUPERDOUTOR_IMAGE_DIR` env > `<db-dir>/img` (i.e. `~/.superdoutor/img` at the canonical default).
- ComfyUI server: `--server` flag > `SUPERDOUTOR_COMFYUI_SERVER` env > `http://127.0.0.1:8188`. The resolved server is echoed in `generate` returns and errors.
- `--db`/`-d` are accepted both before the subcommand (`superdoutor --db PATH list`) and per command (`superdoutor list --db PATH`).
- Commands that need an existing DB fail with `not_initialized` (exit 1, next action `init`) instead of silently creating an empty one. `status`/`guide` never create the DB.

### Discovery

- `superdoutor guide` — full contract: commands, flags, examples, env vars, defaults, exit codes, workflow steps.
- `superdoutor status` — live resolved paths, init state, row counts (stat/read-only; no network probe).
- `superdoutor --help`, `superdoutor help [cmd]`, `superdoutor <cmd> --help` — JSON help on stdout, exit 0.
- `superdoutor --version` / `version` — `{"version": "dev"}` unless built with `-ldflags "-X main.version=<v>"`.

## Canonical workflow

```sh
superdoutor init
superdoutor image copy --path photo.png --model my-model        # returns image id
superdoutor create --image-id <id> --model my-model \
  --positive 'a cat astronaut' --negative 'blurry, lowres'      # or --positive-file/--negative-file ('-' = stdin)
superdoutor list --limit 10                                      # paged, full text; --search/--model/--image-id filters
superdoutor get --id <id>
superdoutor generate --workflow workflow.json --prompt-id <id> --wait
# returns outputs[].view_url; fetch it, then:
superdoutor image copy --path <generated-file> --model my-model
```

Notes:

- `--model` is always required (non-empty) on `create` and `image copy`. `create` warns in `warnings[]` when `--model` differs from the linked image's model.
- `--imageid` is a deprecated alias for `--image-id` (same flag; both work).
- Prompt text from files has trailing blank lines stripped; inline + file for the same field is a validation error.
- `list`/`image list` default `--limit 50` and return `total`/`count`/`limit`/`offset`/`has_more` — an empty listing is a successful `items: []` with the creation flow in `next_actions`.
- `delete` returns `{id, deleted: true, prompt: <pre-delete snapshot>}`.
- `generate` replaces `inputs.text` on the `--pos-node` (default 6) and `--neg-node` (default 7) nodes of a ComfyUI API-format workflow, then POSTs to `<server>/prompt`. Without `--wait` its `next_actions` point at `curl -s <server>/history/<queued_prompt_id>`. With `--wait` it polls that history endpoint (`--poll-interval` seconds, up to `--timeout` seconds); on timeout you get an `upstream_timeout` error (retryable) whose only next action is the history curl — **never re-queue to check status** (that duplicates the generation).

## Commands

`init` · `status` · `guide` · `version` · `help` · `create` · `update` · `list` · `get` · `delete` · `generate` (alias `run`) · `image copy` · `image list` · `tui` (alias `browse`, TTY-guarded).

Run `superdoutor guide` for the authoritative per-command flags/examples — it is generated from the same registry the parser uses.

## Legacy DB migration

An old `./superdoutor.db` in the working directory (including one committed
in this repo root) is **not** auto-moved or copied. When such a file exists
and differs from the resolved DB path, `status` and `guide` warn with the
exact remediation:

- keep using it: pass `--db ./superdoutor.db`, or
- adopt it: `mv ./superdoutor.db <resolved-db-path>` (shown in the warning).

The schema is unchanged, so existing files keep working via `--db`.

Existing ComfyUI setups that relied on the old hardcoded LAN default must
now set `SUPERDOUTOR_COMFYUI_SERVER=http://192.168.100.2:8188` (or pass
`--server`) once; unreachable-server errors name the resolved URL and how
to override it.

## Build

```sh
go build -o superdoutor .
go build -ldflags "-X main.version=1.2.3" -o superdoutor .
```

Requires Go and a C compiler (sqlite3 driver). See `AGENTS.md` for the
same contract aimed at coding agents working in this repo.
