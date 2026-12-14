# AGENTS.md — working on / with superdoutor

This file is the contract for coding agents in this repo. The same contract
ships in the binary (`superdoutor guide`) and in README.md; keep all three
in sync when behaviour changes.

## Rules for agents calling the CLI

1. **Always parse JSON.** Every command prints exactly one JSON envelope:
   stdout on success (`ok:true`), stderr on failure (`ok:false`). Never
   regex prose output — there is none.
2. **Follow `next_actions`.** Each entry is copy-paste runnable with real
   values substituted. Prefer them over inventing workflow steps.
3. **Never call `tui` non-interactively.** It is TTY-guarded and returns a
   structured validation error (exit 2) pointing at `list`/`get`.
4. **Never re-run `generate` to check status.** Without `--wait`, or after a
   `--wait` timeout (`upstream_timeout`, retryable), check
   `curl -s <server>/history/<queued_prompt_id>` from `next_actions`.
   Re-queueing duplicates the generation.
5. **Branch on exit codes / `error.code`, not message text:**
   0 ok · 2 `validation` · 3 `not_found` · 1 runtime
   (`not_initialized` → run `init`; `upstream` retryable on network/5xx).
6. **Expect full data.** Prompt text is never truncated; `image_id` is
   `null` when unset; listings are bounded (`--limit` default 50) and carry
   `total`/`count`/`has_more` — page with `--offset`, don't assume all rows.
7. **Resolve paths, don't guess them.** DB: `--db` > `SUPERDOUTOR_DB` >
   `~/.superdoutor/superdoutor.db`. Images: `SUPERDOUTOR_IMAGE_DIR` >
   `<db-dir>/img`. ComfyUI: `--server` > `SUPERDOUTOR_COMFYUI_SERVER` >
   `http://127.0.0.1:8188`. Returns echo the resolved values (`db_path`,
   `server`); `status`/`guide` report them without creating anything.

## Rules for agents modifying this repo

- The command/flag registry in `cli.go` (`commandSpecs`) is the single
  source of truth for help/guide output — add flags there *and* bind them
  in the handler; never hand-maintain a separate usage string.
- Handlers return `Outcome`; `run()` in `cli.go` is the only place that
  writes envelopes (`output.go`). Use `ContinueOnError` FlagSets
  (`newFlagSet`), reject unknown flags *and* positional args, and convert
  parse failures to validation errors (exit 2) — never `flag.ExitOnError`.
- `run(args, stdout, stderr) int` must stay testable: no direct
  `fmt.Print*` to os.Stdout in handlers, no `os.Exit` outside `main()`.
- DB access: read/write commands use `OpenExisting` (fails
  `not_initialized`, never silently creates a DB in CWD); `init` is the
  only create path; `status` is stat/read-only and must not mutate schema.
- `--model` is required on `create` and `image copy` — do not resurrect
  `devMode()`-style magic defaults keyed off the binary name.
- `--imageid` stays a deprecated alias bound to the same variable as
  `--image-id`; canonical new docs/commands use `--image-id`.
- After changes run: `gofmt -l .`, `go vet ./...`, `go test ./...`, and a
  smoke pass with a temp `HOME` (`status → init → image copy → create →
  list/get → update → delete`, generate against a fake ComfyUI). Confirm
  no `superdoutor.db` appears in the CWD.
- Do not commit `superdoutor.db` or the built `superdoutor` binary changes
  unless explicitly asked; flag in your summary if they changed.
