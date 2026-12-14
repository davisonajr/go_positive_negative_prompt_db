package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// Exit code classes (contract).
const (
	ExitOK         = 0
	ExitRuntime    = 1
	ExitValidation = 2
	ExitNotFound   = 3
)

// schemaVersion is the envelope schema version every command returns.
const schemaVersion = 1

// NextAction is a single copy-paste runnable command an agent can execute.
type NextAction struct {
	Command string `json:"command"`
	Why     string `json:"why"`
}

// ErrorInfo is the machine-readable error body of a failed command envelope.
// It implements error so DB-layer code can return it directly.
type ErrorInfo struct {
	Code      string                 `json:"code"`
	Message   string                 `json:"message"`
	Hint      string                 `json:"hint"`
	Retryable bool                   `json:"retryable"`
	Details   map[string]interface{} `json:"details,omitempty"`
	ExitCode  int                    `json:"-"`
}

func (e *ErrorInfo) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func (e *ErrorInfo) exitCode() int {
	if e != nil && e.ExitCode != 0 {
		return e.ExitCode
	}
	if e == nil {
		return ExitRuntime
	}
	return defaultExitCode(e.Code)
}

func defaultExitCode(code string) int {
	switch code {
	case "validation":
		return ExitValidation
	case "not_found":
		return ExitNotFound
	default:
		return ExitRuntime
	}
}

// successEnvelope is written to stdout on success. data/warnings/next_actions
// are always present (empty lists, never omitted/null).
type successEnvelope struct {
	OK            bool         `json:"ok"`
	Command       string       `json:"command"`
	SchemaVersion int          `json:"schema_version"`
	Data          interface{}  `json:"data"`
	Warnings      []string     `json:"warnings"`
	NextActions   []NextAction `json:"next_actions"`
}

// errorEnvelope is written to stderr on failure.
type errorEnvelope struct {
	OK            bool         `json:"ok"`
	Command       string       `json:"command"`
	SchemaVersion int          `json:"schema_version"`
	Error         *ErrorInfo   `json:"error"`
	NextActions   []NextAction `json:"next_actions"`
}

// marshalEnvelope encodes v as JSON without HTML escaping (so
// copy-pasteable commands keep literal < > & characters).
func marshalEnvelope(v interface{}) ([]byte, error) {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return []byte(strings.TrimRight(buf.String(), "\n")), nil
}

// writeOK writes a success envelope to w and returns the success exit code.
func writeOK(w io.Writer, command string, data interface{}, warnings []string, nextActions []NextAction) int {
	if data == nil {
		data = map[string]interface{}{}
	}
	if warnings == nil {
		warnings = []string{}
	}
	if nextActions == nil {
		nextActions = []NextAction{}
	}
	env := successEnvelope{
		OK: true, Command: command, SchemaVersion: schemaVersion,
		Data: data, Warnings: warnings, NextActions: nextActions,
	}
	enc, err := marshalEnvelope(env)
	if err != nil {
		fmt.Fprintln(w, `{"ok":false,"command":"`+command+`","schema_version":1,"error":{"code":"io","message":"failed to encode envelope","hint":"run 'superdoutor guide'","retryable":false},"next_actions":[{"command":"superdoutor guide","why":"read the CLI contract"}]}`)
		return ExitRuntime
	}
	w.Write(enc)
	w.Write([]byte("\n"))
	return ExitOK
}

// writeError writes a failure envelope to w and returns the error's exit code.
func writeError(w io.Writer, command string, errInfo *ErrorInfo, nextActions []NextAction) int {
	if errInfo == nil {
		errInfo = &ErrorInfo{Code: "db", Message: "unknown error", Hint: "run 'superdoutor guide'", Retryable: false, ExitCode: ExitRuntime}
	}
	if len(nextActions) == 0 {
		nextActions = guideNext()
	}
	env := errorEnvelope{
		OK: false, Command: command, SchemaVersion: schemaVersion,
		Error: errInfo, NextActions: nextActions,
	}
	enc, err := marshalEnvelope(env)
	if err != nil {
		fmt.Fprintln(w, `{"ok":false,"command":"`+command+`","schema_version":1,"error":{"code":"io","message":"failed to encode envelope","hint":"run 'superdoutor guide'","retryable":false},"next_actions":[{"command":"superdoutor guide","why":"read the CLI contract"}]}`)
		return ExitRuntime
	}
	w.Write(enc)
	w.Write([]byte("\n"))
	return errInfo.exitCode()
}

// Outcome is the structured result returned by a command handler.
type Outcome struct {
	Command     string // optional envelope command override (e.g. "image copy")
	Data        interface{}
	Warnings    []string
	NextActions []NextAction
	Err         *ErrorInfo
}

// errOutcome wraps a pre-built error as a failure Outcome with next_actions.
func errOutcome(errInfo *ErrorInfo, actions []NextAction) Outcome {
	return Outcome{Err: errInfo, NextActions: actions}
}

// outcomeFromErr converts any error to a failure Outcome.
func outcomeFromErr(err error, actions []NextAction) Outcome {
	return Outcome{Err: toErrorInfo(err), NextActions: actions}
}

// toErrorInfo converts an arbitrary error to *ErrorInfo.
func toErrorInfo(err error) *ErrorInfo {
	if err == nil {
		return nil
	}
	var ei *ErrorInfo
	if errors.As(err, &ei) {
		return ei
	}
	code := "db"
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		code = "io"
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		code = "io"
	}
	return &ErrorInfo{
		Code:      code,
		Message:   err.Error(),
		Hint:      "run 'superdoutor status' to verify the resolved database, or 'superdoutor guide'",
		Retryable: false,
		Details:   map[string]interface{}{"error": err.Error()},
		ExitCode:  ExitRuntime,
	}
}

// validationErr builds a usage/validation error (exit 2).
func validationErr(message, hint string, details map[string]interface{}) *ErrorInfo {
	if hint == "" {
		hint = "run 'superdoutor guide' to see the CLI contract"
	}
	return &ErrorInfo{Code: "validation", Message: message, Hint: hint, Retryable: false, Details: details, ExitCode: ExitValidation}
}

// notFoundErr builds a not-found error (exit 3).
func notFoundErr(message, hint string, details map[string]interface{}) *ErrorInfo {
	if hint == "" {
		hint = "run 'superdoutor list' to find a valid id, or 'superdoutor image list' for image ids"
	}
	return &ErrorInfo{Code: "not_found", Message: message, Hint: hint, Retryable: false, Details: details, ExitCode: ExitNotFound}
}

// runtimeErr builds a runtime error with an explicit machine code (exit 1).
func runtimeErr(code, message, hint string, details map[string]interface{}, retryable bool) *ErrorInfo {
	if hint == "" {
		hint = "run 'superdoutor status' to verify the resolved database and defaults, or 'superdoutor guide'"
	}
	return &ErrorInfo{Code: code, Message: message, Hint: hint, Retryable: retryable, Details: details, ExitCode: ExitRuntime}
}

// upstreamErr builds an upstream (ComfyUI/network) failure (exit 1).
func upstreamErr(message, hint string, details map[string]interface{}, retryable bool) *ErrorInfo {
	return runtimeErr("upstream", message, hint, details, retryable)
}

// notInitializedError builds the not_initialized error (exit 1) pointing at init.
func notInitializedError(path string) *ErrorInfo {
	return &ErrorInfo{
		Code:      "not_initialized",
		Message:   fmt.Sprintf("database file not found: %s", path),
		Hint:      "run 'superdoutor init' to create the database, or pass --db <path>",
		Retryable: false,
		Details:   map[string]interface{}{"db_path": path},
		ExitCode:  ExitRuntime,
	}
}

// nextActionsForError returns default next actions for an error code.
func nextActionsForError(e *ErrorInfo) []NextAction {
	if e != nil && e.Code == "not_initialized" {
		return []NextAction{{Command: "superdoutor init", Why: "create the database"}}
	}
	return guideNext()
}

// ---------------------------------------------------------------------------
// Prompt / Image DTOs (snake_case; image_id is *int64 so null is emitted).
// ---------------------------------------------------------------------------

// PromptDTO is the JSON-serialized form of a Prompt.
type PromptDTO struct {
	ID        int64  `json:"id"`
	Positive  string `json:"positive"`
	Negative  string `json:"negative"`
	Model     string `json:"model"`
	ImageID   *int64 `json:"image_id"`
	CreatedAt string `json:"created_at"`
}

// ImageDTO is the JSON-serialized form of an Image.
type ImageDTO struct {
	ID        int64  `json:"id"`
	Path      string `json:"path"`
	FullPath  string `json:"full_path,omitempty"`
	Bytes     int64  `json:"bytes,omitempty"`
	Model     string `json:"model"`
	CreatedAt string `json:"created_at"`
}

// PromptDTOFrom builds the DTO for a stored Prompt (image_id null when unset).
func PromptDTOFrom(p Prompt) PromptDTO {
	var imageID *int64
	if p.ImageID.Valid {
		id := p.ImageID.Int64
		imageID = &id
	}
	return PromptDTO{ID: p.ID, Positive: p.Positive, Negative: p.Negative, Model: p.Model, ImageID: imageID, CreatedAt: p.CreatedAt}
}

// ImageDTOFrom builds the DTO for a stored Image.
func ImageDTOFrom(img Image) ImageDTO {
	return ImageDTO{ID: img.ID, Path: img.Path, Model: img.Model, CreatedAt: img.CreatedAt}
}

// promptDataMap returns the prompt fields flattened, plus a nested "prompt"
// object, so agents can read either data.id or data.prompt.id.
func promptDataMap(p Prompt, dbPath string) map[string]interface{} {
	dto := PromptDTOFrom(p)
	m := map[string]interface{}{
		"id": dto.ID, "positive": dto.Positive, "negative": dto.Negative,
		"model": dto.Model, "image_id": dto.ImageID, "created_at": dto.CreatedAt,
		"prompt": dto,
	}
	if dbPath != "" {
		m["db_path"] = dbPath
	}
	return m
}

// imageDataMap returns the image fields flattened plus a nested "image".
func imageDataMap(dto ImageDTO, dbPath string) map[string]interface{} {
	m := map[string]interface{}{
		"id": dto.ID, "path": dto.Path, "model": dto.Model, "created_at": dto.CreatedAt,
		"image": dto,
	}
	if dto.FullPath != "" {
		m["full_path"] = dto.FullPath
	}
	if dto.Bytes != 0 {
		m["bytes"] = dto.Bytes
	}
	if dbPath != "" {
		m["db_path"] = dbPath
	}
	return m
}

// ---------------------------------------------------------------------------
// Shared next_actions builders.
// ---------------------------------------------------------------------------

func guideNext() []NextAction {
	return []NextAction{{Command: "superdoutor guide", Why: "read the CLI contract and workflow"}}
}

func statusNext() []NextAction {
	return []NextAction{{Command: "superdoutor status", Why: "verify the resolved DB/image directories"}}
}

func initNext() []NextAction {
	return []NextAction{{Command: "superdoutor init", Why: "create the database if it is missing"}}
}

func getNext(id int64) []NextAction {
	return []NextAction{
		{Command: fmt.Sprintf("superdoutor generate --prompt-id %d", id), Why: "queue a ComfyUI generation for the duplet"},
		{Command: fmt.Sprintf("superdoutor update --id %d", id), Why: "modify the stored prompt"},
	}
}

func imageCopyExample() NextAction {
	return NextAction{Command: "superdoutor image copy --path <image-file> --model <model>", Why: "copy a local image into the image dir and get its id"}
}

func createAfterImageCopy(imageID int64, model string) NextAction {
	return NextAction{
		Command: fmt.Sprintf("superdoutor create --image-id %d --model %s --positive <positive> --negative <negative>", imageID, shellArg(model)),
		Why:     "create a prompt linked to the image id",
	}
}

func createExample() NextAction {
	return NextAction{Command: "superdoutor create --image-id <image-id> --model <model> --positive <positive> --negative <negative>", Why: "create a prompt duplet linked to an image"}
}

// shellArg returns s unchanged when it is shell-safe, else a quoted form.
func shellArg(s string) string {
	if s == "" {
		return `""`
	}
	safe := true
	for _, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			strings.ContainsRune("_@%+=:,./-", r)
		if !ok {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return strconv.Quote(s)
}

// listNextCommand builds a runnable next-page command preserving filters.
func listNextCommand(limit, offset int, search, model string, imageID int64, isImage bool) string {
	base := "superdoutor list"
	if isImage {
		base = "superdoutor image list"
	}
	var b strings.Builder
	b.WriteString(base)
	fmt.Fprintf(&b, " --limit %d --offset %d", limit, offset)
	if search != "" {
		b.WriteString(" --search " + shellArg(search))
	}
	if model != "" {
		b.WriteString(" --model " + shellArg(model))
	}
	if imageID > 0 {
		fmt.Fprintf(&b, " --image-id %d", imageID)
	}
	return b.String()
}
