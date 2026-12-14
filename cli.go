package main

import (
	"fmt"
	"io"
	"strings"
)

// commandAliases maps historical/alias command names to canonical names.
var commandAliases = map[string]string{
	"run":    "generate",
	"browse": "tui",
}

// FlagDef is a single flag definition shared by the registry (help surface).
type FlagDef struct {
	Name     string
	Value    string
	Short    []string
	Default  string
	Usage    string
	Required bool
}

// CommandSpec describes one command. Flags is a slice (source order) so help
// output is deterministic.
type CommandSpec struct {
	Name        string
	Description string
	Usage       string
	Flags       []FlagDef
	Examples    []string
}

// commandSpecs is the single source of truth for help/guide generation.
var commandSpecs = []CommandSpec{
	{
		Name: "init", Description: "Initialize the database (create if absent, ensure schema, create image dir).",
		Usage:    "superdoutor init [--db PATH]",
		Flags:    []FlagDef{{Name: "db", Value: "PATH", Short: []string{"d"}, Usage: "database path (default ~/.superdoutor/superdoutor.db)"}},
		Examples: []string{"superdoutor init"},
	},
	{
		Name: "status", Description: "Live status: resolved DB path, image dir, row counts and defaults. Stat/read-only only; never creates the DB.",
		Usage:    "superdoutor status [--db PATH]",
		Flags:    []FlagDef{{Name: "db", Value: "PATH", Short: []string{"d"}, Usage: "database path (default ~/.superdoutor/superdoutor.db)"}},
		Examples: []string{"superdoutor status"},
	},
	{
		Name: "guide", Description: "Print the CLI contract: envelope, commands, flags, env vars, defaults, exit codes.",
		Usage:    "superdoutor guide [--db PATH]",
		Flags:    []FlagDef{{Name: "db", Value: "PATH", Short: []string{"d"}, Usage: "database path to echo in resolved defaults"}},
		Examples: []string{"superdoutor guide"},
	},
	{
		Name: "version", Description: "Print the superdoutor version.",
		Usage:    "superdoutor version",
		Flags:    []FlagDef{},
		Examples: []string{"superdoutor --version"},
	},
	{
		Name: "help", Description: "Show JSON help for a named command (default: overview).",
		Usage:    "superdoutor help [command]",
		Flags:    []FlagDef{},
		Examples: []string{"superdoutor help create", "superdoutor create --help"},
	},
	{
		Name: "create", Description: "Create a positive/negative prompt duplet linked to an existing image. --model and --image-id are always required.",
		Usage: "superdoutor create --positive P --negative N --image-id ID --model M [--positive-file F] [--negative-file F] [--db PATH]",
		Flags: []FlagDef{
			{Name: "positive", Value: "TEXT", Usage: "positive prompt text (or --positive-file)", Required: true},
			{Name: "negative", Value: "TEXT", Usage: "negative prompt text (or --negative-file)", Required: true},
			{Name: "positive-file", Value: "PATH", Usage: "positive prompt file, or '-' for stdin (mutually exclusive with --positive)"},
			{Name: "negative-file", Value: "PATH", Usage: "negative prompt file, or '-' for stdin (mutually exclusive with --negative)"},
			{Name: "image-id", Value: "ID", Usage: "image id to link a duplet to (canonical form)", Required: true},
			{Name: "imageid", Value: "ID", Usage: "deprecated alias for --image-id"},
			{Name: "model", Value: "NAME", Short: []string{"m"}, Usage: "model name used to generate (required)", Required: true},
			{Name: "db", Value: "PATH", Short: []string{"d"}, Usage: "database path (default ~/.superdoutor/superdoutor.db)"},
		},
		Examples: []string{
			"superdoutor create --positive 'p' --negative 'n' --image-id 1 --model my-model",
			"superdoutor create --positive-file p.txt --negative-file - --image-id 1 --model my-model",
		},
	},
	{
		Name: "update", Description: "Update positive and/or negative prompt of an existing duplet.",
		Usage: "superdoutor update --id ID [--positive P] [--negative N] [--positive-file F] [--negative-file F] [--db PATH]",
		Flags: []FlagDef{
			{Name: "id", Value: "ID", Usage: "prompt id (required)", Required: true},
			{Name: "positive", Value: "TEXT", Usage: "new positive prompt (or --positive-file)"},
			{Name: "negative", Value: "TEXT", Usage: "new negative prompt (or --negative-file)"},
			{Name: "positive-file", Value: "PATH", Usage: "positive prompt file, or '-' for stdin (mutually exclusive with --positive)"},
			{Name: "negative-file", Value: "PATH", Usage: "negative prompt file, or '-' for stdin (mutually exclusive with --negative)"},
			{Name: "db", Value: "PATH", Short: []string{"d"}, Usage: "database path (default ~/.superdoutor/superdoutor.db)"},
		},
		Examples: []string{"superdoutor update --id 1 --positive 'new p'"},
	},
	{
		Name: "list", Description: "List prompts with bounded paging and filters (default limit 50). Full untruncated prompt text is returned.",
		Usage: "superdoutor list [--limit N --offset N --search S --model M --image-id ID] [--db PATH]",
		Flags: []FlagDef{
			{Name: "limit", Value: "N", Default: "50", Usage: "max items per page (default 50)"},
			{Name: "offset", Value: "N", Usage: "items to skip for paging"},
			{Name: "search", Value: "STRING", Usage: "substring match on positive or negative text"},
			{Name: "model", Value: "NAME", Short: []string{"m"}, Usage: "filter by stored model"},
			{Name: "image-id", Value: "ID", Usage: "filter by linked image id"},
			{Name: "imageid", Value: "ID", Usage: "deprecated alias for --image-id"},
			{Name: "db", Value: "PATH", Short: []string{"d"}, Usage: "database path (default ~/.superdoutor/superdoutor.db)"},
		},
		Examples: []string{"superdoutor list --limit 10 --offset 0", "superdoutor list --search 'cat' --model my-model"},
	},
	{
		Name: "get", Description: "Read one full prompt duplet by id (image_id is null when unset).",
		Usage: "superdoutor get --id ID [--db PATH]",
		Flags: []FlagDef{
			{Name: "id", Value: "ID", Usage: "prompt id (required)", Required: true},
			{Name: "db", Value: "PATH", Short: []string{"d"}, Usage: "database path (default ~/.superdoutor/superdoutor.db)"},
		},
		Examples: []string{"superdoutor get --id 1"},
	},
	{
		Name: "delete", Description: "Delete one prompt duplet by id; returns a snapshot of what was deleted.",
		Usage: "superdoutor delete --id ID [--db PATH]",
		Flags: []FlagDef{
			{Name: "id", Value: "ID", Usage: "prompt id (required)", Required: true},
			{Name: "db", Value: "PATH", Short: []string{"d"}, Usage: "database path (default ~/.superdoutor/superdoutor.db)"},
		},
		Examples: []string{"superdoutor delete --id 1"},
	},
	{
		Name: "generate", Description: "Queue a ComfyUI generation. With --wait, poll /history/{prompt_id} until complete, error or timeout. Never re-run to check status; use the history URL in next_actions.",
		Usage: "superdoutor generate --workflow PATH [--prompt-id ID | --positive P --negative N] [--wait] [--server URL] [--timeout SECONDS] [--poll-interval SECONDS] [--pos-node N] [--neg-node N] [--db PATH]",
		Flags: []FlagDef{
			{Name: "workflow", Value: "PATH", Usage: "path to workflow JSON file (API format) (required)", Required: true},
			{Name: "prompt-id", Value: "ID", Usage: "prompt id from the database (fetches its prompts)"},
			{Name: "positive", Value: "TEXT", Usage: "positive prompt (with --negative, or --prompt-id)"},
			{Name: "negative", Value: "TEXT", Usage: "negative prompt (with --positive, or --prompt-id)"},
			{Name: "model", Value: "NAME", Short: []string{"m"}, Usage: "model name (accepted for compatibility; not sent to ComfyUI)"},
			{Name: "server", Value: "URL", Short: []string{"s"}, Default: "http://127.0.0.1:8188", Usage: "ComfyUI server URL (flag > SUPERDOUTOR_COMFYUI_SERVER > http://127.0.0.1:8188)"},
			{Name: "timeout", Value: "SECONDS", Default: "30", Usage: "queue request timeout and, with --wait, overall wait timeout in seconds (Go durations like 30s also accepted)"},
			{Name: "wait", Value: "", Usage: "poll /history/{prompt_id} until complete/error/timeout"},
			{Name: "poll-interval", Value: "SECONDS", Default: "2", Usage: "seconds between history polls with --wait (Go durations also accepted)"},
			{Name: "pos-node", Value: "N", Short: []string{"p"}, Default: "6", Usage: "positive prompt node id in workflow JSON (its inputs.text is replaced)"},
			{Name: "neg-node", Value: "N", Short: []string{"n"}, Default: "7", Usage: "negative prompt node id in workflow JSON (its inputs.text is replaced)"},
			{Name: "client-id", Value: "ID", Short: []string{"c"}, Default: "superdoutor-cli", Usage: "ComfyUI client id"},
			{Name: "db", Value: "PATH", Short: []string{"d"}, Usage: "database path (default ~/.superdoutor/superdoutor.db)"},
		},
		Examples: []string{
			"superdoutor generate --workflow workflow.json --prompt-id 1 --wait",
			"superdoutor generate --workflow workflow.json --positive 'p' --negative 'n'",
		},
	},
	{
		Name: "image", Description: "Image management: 'image copy' copies a local image into the image dir and stores its id; 'image list' lists stored images with paging/filters.",
		Usage: "superdoutor image copy --path PATH --model M [--db PATH] | superdoutor image list [--limit N --offset N --search S --model M --image-id ID] [--db PATH]",
		Flags: []FlagDef{
			{Name: "path", Value: "PATH", Usage: "path to source image (required for copy)", Required: true},
			{Name: "model", Value: "NAME", Short: []string{"m"}, Usage: "model name (required for copy; filter for list)", Required: true},
			{Name: "limit", Value: "N", Default: "50", Usage: "max items per page for list (default 50)"},
			{Name: "offset", Value: "N", Usage: "items to skip for paging (list)"},
			{Name: "search", Value: "STRING", Usage: "substring match on stored path or model (list)"},
			{Name: "image-id", Value: "ID", Usage: "filter by image id (list)"},
			{Name: "db", Value: "PATH", Short: []string{"d"}, Usage: "database path (default ~/.superdoutor/superdoutor.db)"},
		},
		Examples: []string{
			"superdoutor image copy --path photo.png --model my-model",
			"superdoutor image list --limit 10 --offset 0",
		},
	},
	{
		Name: "tui", Description: "Interactive TUI browser of prompts (alias: browse). Guarded: when stdin/stdout is not a TTY it returns a structured validation error pointing at list/get. No other TUI behaviour.",
		Usage:    "superdoutor tui [--db PATH]",
		Flags:    []FlagDef{{Name: "db", Value: "PATH", Short: []string{"d"}, Usage: "database path (default ~/.superdoutor/superdoutor.db)"}},
		Examples: []string{"superdoutor tui"},
	},
}

func findSpec(name string) (CommandSpec, bool) {
	for _, s := range commandSpecs {
		if s.Name == canonicalName(name) {
			return s, true
		}
	}
	return CommandSpec{}, false
}

func commandNames() []string {
	out := make([]string, 0, len(commandSpecs))
	for _, s := range commandSpecs {
		out = append(out, s.Name)
	}
	return out
}

func canonicalName(name string) string {
	if c, ok := commandAliases[name]; ok {
		return c
	}
	return name
}

func currentVersion() string {
	if v := versionValue(); v != "" {
		return v
	}
	return "dev"
}

// flagHelpList renders spec flags as JSON-ready maps (source order kept).
func flagHelpList(spec CommandSpec) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(spec.Flags))
	for _, fd := range spec.Flags {
		short := fd.Short
		if short == nil {
			short = []string{}
		}
		out = append(out, map[string]interface{}{
			"name": fd.Name, "value": fd.Value, "short": short,
			"default": fd.Default, "usage": fd.Usage, "required": fd.Required,
		})
	}
	return out
}

// commandHelpObject renders a per-command help object from the registry.
func commandHelpObject(name string) map[string]interface{} {
	canon := canonicalName(name)
	spec, ok := findSpec(canon)
	if !ok {
		return map[string]interface{}{
			"command": name, "name": name,
			"description": fmt.Sprintf("unknown command %q", name),
			"usage":       name, "flags": []map[string]interface{}{}, "examples": []string{},
		}
	}
	return map[string]interface{}{
		"command": spec.Name, "name": spec.Name,
		"description": spec.Description, "usage": spec.Usage,
		"flags": flagHelpList(spec), "examples": spec.Examples,
	}
}

func commandHelpOverview() map[string]interface{} {
	return map[string]interface{}{
		"command": "help", "name": "help",
		"description": "superdoutor manages positive/negative prompt duplets in sqlite. Every command returns one JSON envelope (stdout on success, stderr on failure). Run 'superdoutor guide' for the full contract.",
		"usage":       "superdoutor <command> [flags]",
		"commands":    commandNames(),
		"flags":       []map[string]interface{}{},
		"examples":    []string{"superdoutor guide", "superdoutor status", "superdoutor help create"},
	}
}

func commandHelp(name string) map[string]interface{} {
	if name == "" {
		return commandHelpOverview()
	}
	return commandHelpObject(name)
}

// cliContext carries the injected writers/reader and global --db into handlers.
type cliContext struct {
	stdout   io.Writer
	stderr   io.Writer
	stdin    io.Reader
	globalDB string
}

// resolveDB implements flag > leading --db > env > ~/.superdoutor/superdoutor.db.
func (ctx *cliContext) resolveDB(flagVal string) (string, error) {
	if flagVal != "" {
		return flagVal, nil
	}
	if ctx != nil && ctx.globalDB != "" {
		return ctx.globalDB, nil
	}
	return DBPath()
}

// openExistingDB resolves and opens the DB, returning a failure Outcome on error.
func (ctx *cliContext) openExistingDB(flagVal string) (*dbHandle, *Outcome) {
	path, err := ctx.resolveDB(flagVal)
	if err != nil {
		o := errOutcome(runtimeErr("io", "failed to resolve database path: "+err.Error(), "check $SUPERDOUTOR_DB or $HOME, or pass --db <path>", nil, false), guideNext())
		return nil, &o
	}
	db, err := OpenExisting(path)
	if err != nil {
		ei := toErrorInfo(err)
		o := errOutcome(ei, nextActionsForError(ei))
		return nil, &o
	}
	return &dbHandle{db: db, path: path}, nil
}

// run is the entry point: main() = os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)).
func run(args []string, stdout, stderr io.Writer) int {
	ctx := &cliContext{stdout: stdout, stderr: stderr, stdin: effectiveStdin()}
	if len(args) == 0 {
		return writeError(stderr, "", validationErr(
			"No superdoutor command given.",
			"Run 'superdoutor guide' to see the CLI contract, or 'superdoutor <command> [flags]'",
			map[string]interface{}{"commands": commandNames()},
		), guideNext())
	}
	// Strip leading --db/-d PATH, --help and --version before the subcommand.
	i := 0
	for i < len(args) {
		tok := args[i]
		switch {
		case tok == "--db" || tok == "-d":
			if i+1 >= len(args) {
				return writeError(stderr, "", validationErr("--db requires a path value", "pass --db <path> before the command, or after it", nil), guideNext())
			}
			ctx.globalDB = args[i+1]
			i += 2
		case strings.HasPrefix(tok, "--db="):
			ctx.globalDB = strings.TrimPrefix(tok, "--db=")
			i++
		case tok == "--help" || tok == "-h" || tok == "-help":
			target := ""
			if i+1 < len(args) {
				if _, ok := findSpec(args[i+1]); ok {
					target = args[i+1]
				}
			}
			return writeOK(stdout, "help", commandHelp(target), nil, guideNext())
		case tok == "--version":
			return writeOK(stdout, "version", map[string]interface{}{"version": currentVersion()}, nil, guideNext())
		default:
			goto dispatchRest
		}
	}
dispatchRest:
	if i >= len(args) {
		return writeError(stderr, "", validationErr(
			"No superdoutor command given.",
			"Run 'superdoutor guide' to see the CLI contract, or 'superdoutor <command> [flags]'",
			map[string]interface{}{"commands": commandNames()},
		), guideNext())
	}
	return dispatch(ctx, args[i:], stdout, stderr)
}

func dispatch(ctx *cliContext, args []string, stdout, stderr io.Writer) int {
	name, rest := splitCommand(args)
	if name == "" {
		return writeError(stderr, "", validationErr("No superdoutor command given.", "Run 'superdoutor guide'", map[string]interface{}{"commands": commandNames()}), guideNext())
	}
	canonical := canonicalName(name)
	switch canonical {
	case "init", "status", "guide", "version", "help", "create", "list", "get", "update", "delete", "generate", "image", "tui":
		// Per-command help: <cmd> --help / -h -> JSON help on stdout, exit 0.
		// For "help"/"version" there is no extra help target beyond overview.
		if hasHelpToken(rest) && canonical != "help" {
			return writeOK(stdout, "help", commandHelpObject(canonical), nil, guideNext())
		}
		return runHandler(ctx, canonical, rest, stdout, stderr)
	default:
		return writeError(stderr, name, validationErr(
			fmt.Sprintf("unknown command: %s", name),
			"Run 'superdoutor guide' to see the available commands",
			map[string]interface{}{"commands": commandNames()},
		), guideNext())
	}
}

func runHandler(ctx *cliContext, command string, args []string, stdout, stderr io.Writer) int {
	var out Outcome
	switch command {
	case "init":
		out = cmdInit(ctx, args)
	case "status":
		out = cmdStatus(ctx, args)
	case "guide":
		out = cmdGuide(ctx, args)
	case "version":
		out = cmdVersion(ctx, args)
	case "help":
		out = cmdHelp(ctx, args)
	case "create":
		out = cmdCreate(ctx, args)
	case "list":
		out = cmdList(ctx, args)
	case "get":
		out = cmdGet(ctx, args)
	case "update":
		out = cmdUpdate(ctx, args)
	case "delete":
		out = cmdDelete(ctx, args)
	case "generate":
		out = cmdGenerate(ctx, args)
	case "image":
		out = cmdImage(ctx, args)
	case "tui":
		out = cmdTUI(ctx, args)
	default:
		out = errOutcome(validationErr(fmt.Sprintf("unknown command: %s", command), "Run 'superdoutor guide'", map[string]interface{}{"commands": commandNames()}), guideNext())
	}
	envCmd := command
	if out.Command != "" {
		envCmd = out.Command
	} else if command == "help" && out.Err == nil {
		// help envelope command stays "help"
		envCmd = "help"
	}
	if out.Err != nil {
		return writeError(stderr, envCmd, out.Err, out.NextActions)
	}
	return writeOK(stdout, envCmd, out.Data, out.Warnings, out.NextActions)
}

// cmdVersion returns {version} (ldflags -X main.version, else "dev").
func cmdVersion(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("version")
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("version", err)
	}
	if o := checkNoArgs("version", rest); o != nil {
		return *o
	}
	return Outcome{Data: map[string]interface{}{"version": currentVersion()}, NextActions: guideNext()}
}

// cmdHelp returns overview or per-command help; unknown names are validation errors.
func cmdHelp(ctx *cliContext, args []string) Outcome {
	// help takes a bare command name, not flags.
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			return errOutcome(validationErr(fmt.Sprintf("invalid flags for help: %s", a), "Run 'superdoutor help' or 'superdoutor help <command>'", nil), guideNext())
		}
	}
	if len(args) == 0 {
		return Outcome{Data: commandHelpOverview(), NextActions: guideNext()}
	}
	target := args[0]
	// Support "help image copy" / "help image list".
	if canonicalName(target) == "image" && len(args) > 1 {
		return Outcome{Data: commandHelpObject("image"), NextActions: guideNext()}
	}
	if len(args) > 1 {
		return errOutcome(validationErr(fmt.Sprintf("unexpected arguments for help: %s", strings.Join(args, " ")), "Run 'superdoutor help <command>' for one command", map[string]interface{}{"arguments": args}), guideNext())
	}
	if _, ok := findSpec(target); !ok {
		return errOutcome(validationErr(
			fmt.Sprintf("unknown command: %s", target),
			"Run 'superdoutor guide' to see the available commands",
			map[string]interface{}{"commands": commandNames()},
		), guideNext())
	}
	return Outcome{Data: commandHelpObject(target), NextActions: guideNext()}
}
