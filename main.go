package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch cmd {
	case "init":
		err = cmdInit(args)
	case "create":
		err = cmdCreate(args)
	case "list":
		err = cmdList(args)
	case "tui", "browse":
		err = cmdTUI(args)
	case "get":
		err = cmdGet(args)
	case "update":
		err = cmdUpdate(args)
	case "delete":
		err = cmdDelete(args)
	case "generate", "run":
		err = cmdGenerate(args)
	case "image":
		err = cmdImage(args)
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		usage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// splitDB pulls out --db/-d PATH from args, returning the path and the rest.
func splitDB(args []string) (string, []string) {
	path := ""
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--db", "-d":
			if i+1 < len(args) {
				path = args[i+1]
				i++
			}
		default:
			rest = append(rest, args[i])
		}
	}
	return path, rest
}

func devMode() bool {
	return filepath.Base(os.Args[0]) == "main"
}

func cmdInit(args []string) error {
	path, _ := splitDB(args)
	if path == "" {
		p, err := DBPath()
		if err != nil {
			return err
		}
		path = p
	}
	if err := Init(path); err != nil {
		return err
	}
	fmt.Printf("initialized database at %s\n", path)
	return nil
}

func cmdCreate(args []string) error {
	fs := flag.NewFlagSet("create", flag.ExitOnError)
	positive := fs.String("positive", "", "positive prompt (required)")
	negative := fs.String("negative", "", "negative prompt (required)")
	model := fs.String("model", "", "model name used to generate (required in a production build, defaults to \"user\" when run via `go run`)")
	imageID := fs.Int64("imageid", 0, "image id to link a duplet to (required)")
	path := fs.String("db", "", "database path (default /superdoutor.db)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *positive == "" || *negative == "" {
		return fmt.Errorf("--positive and --negative are required")
	}
	if *imageID <= 0 {
		return fmt.Errorf("--imageid is required")
	}
	if !devMode() && *model == "" {
		return fmt.Errorf("--model is required (production build)")
	}
	db, err := openDB(*path)
	if err != nil {
		return err
	}
	defer db.Close()

	p, err := Create(db, *positive, *negative, *model, *imageID)
	if err != nil {
		return err
	}
	fmt.Printf("created prompt #%d (model: %s, image: #%d)\n", p.ID, p.Model, *imageID)
	return nil
}

func cmdList(args []string) error {
	path, _ := splitDB(args)
	db, err := openDB(path)
	if err != nil {
		return err
	}
	defer db.Close()

	list, err := List(db)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("no prompts found")
		return nil
	}
	fmt.Printf("%-5s  %-30s  %-30s  %s\n", "ID", "POSITIVE", "NEGATIVE", "CREATED")
	fmt.Println("-----------------------------------------------------------------------------")
	for _, p := range list {
		fmt.Printf("%-5d  %-30s  %-30s  %s\n", p.ID, truncate(p.Positive, 30), truncate(p.Negative, 30), p.CreatedAt)
	}
	return nil
}

func cmdGet(args []string) error {
	path, rest := splitDB(args)
	fs := flag.NewFlagSet("get", flag.ExitOnError)
	id := fs.Int64("id", 0, "prompt id (required)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if *id <= 0 {
		return fmt.Errorf("--id is required")
	}
	db, err := openDB(path)
	if err != nil {
		return err
	}
	defer db.Close()

	p, err := Get(db, *id)
	if err != nil {
		return err
	}
	fmt.Printf("#%d\n  positive:   %s\n  negative:   %s\n  created_at: %s\n", p.ID, p.Positive, p.Negative, p.CreatedAt)
	if p.ImageID.Valid {
		fmt.Printf("  image_id:   #%d\n", p.ImageID.Int64)
	}
	return nil
}

func cmdUpdate(args []string) error {
	path, rest := splitDB(args)
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	id := fs.Int64("id", 0, "prompt id (required)")
	positive := fs.String("positive", "", "new positive prompt")
	negative := fs.String("negative", "", "new negative prompt")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if *id <= 0 {
		return fmt.Errorf("--id is required")
	}
	if *positive == "" && *negative == "" {
		return fmt.Errorf("provide at least one of --positive/--negative")
	}
	db, err := openDB(path)
	if err != nil {
		return err
	}
	defer db.Close()

	p, err := Update(db, *id, *positive, *negative)
	if err != nil {
		return err
	}
	fmt.Printf("updated prompt #%d\n", p.ID)
	return nil
}

func cmdDelete(args []string) error {
	path, rest := splitDB(args)
	fs := flag.NewFlagSet("delete", flag.ExitOnError)
	id := fs.Int64("id", 0, "prompt id (required)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if *id <= 0 {
		return fmt.Errorf("--id is required")
	}
	db, err := openDB(path)
	if err != nil {
		return err
	}
	defer db.Close()

	if err := Delete(db, *id); err != nil {
		return err
	}
	fmt.Printf("deleted prompt #%d\n", id)
	return nil
}

func cmdGenerate(args []string) error {
	fs := flag.NewFlagSet("generate", flag.ExitOnError)
	workflow := fs.String("workflow", "", "path to workflow JSON file (API format, required)")
	promptID := fs.Int64("prompt-id", 0, "prompt ID from database")
	positive := fs.String("positive", "", "positive prompt")
	negative := fs.String("negative", "", "negative prompt")
	server := fs.String("server", "http://192.168.100.2:8188", "ComfyUI server URL")
	clientID := fs.String("client-id", "superdoutor-cli", "ComfyUI client ID")
	posNode := fs.String("pos-node", "6", "positive prompt node ID in workflow JSON")
	negNode := fs.String("neg-node", "7", "negative prompt node ID in workflow JSON")
	dbPath := fs.String("db", "", "database path")

	if err := fs.Parse(args); err != nil {
		return err
	}

	if *workflow == "" {
		return fmt.Errorf("--workflow is required")
	}

	// Fetch prompts from DB if prompt-id is provided
	if *promptID > 0 {
		db, err := openDB(*dbPath)
		if err != nil {
			return err
		}
		defer db.Close()
		p, err := Get(db, *promptID)
		if err != nil {
			return err
		}
		*positive = p.Positive
		*negative = p.Negative
	}

	if *positive == "" || *negative == "" {
		return fmt.Errorf("both positive and negative prompts are required (provide --prompt-id, or --positive and --negative)")
	}

	// Read workflow JSON
	data, err := os.ReadFile(*workflow)
	if err != nil {
		return fmt.Errorf("failed to read workflow: %w", err)
	}

	var workflowMap map[string]interface{}
	if err := json.Unmarshal(data, &workflowMap); err != nil {
		return fmt.Errorf("failed to parse workflow JSON: %w", err)
	}

	// Inject positive prompt
	if node, ok := workflowMap[*posNode].(map[string]interface{}); ok {
		if inputs, ok := node["inputs"].(map[string]interface{}); ok {
			inputs["text"] = *positive
		}
	} else {
		return fmt.Errorf("positive node '%s' not found in workflow", *posNode)
	}

	// Inject negative prompt
	if node, ok := workflowMap[*negNode].(map[string]interface{}); ok {
		if inputs, ok := node["inputs"].(map[string]interface{}); ok {
			inputs["text"] = *negative
		}
	} else {
		return fmt.Errorf("negative node '%s' not found in workflow", *negNode)
	}

	// Build ComfyUI API payload
	payload := map[string]interface{}{
		"prompt":    workflowMap,
		"client_id": *clientID,
	}

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal payload: %w", err)
	}

	// Send POST request to ComfyUI /prompt endpoint
	url := strings.TrimRight(*server, "/") + "/prompt"
	req, err := http.NewRequest("POST", url, bytes.NewReader(payloadBytes))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request to ComfyUI: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server returned status %d: %s", resp.StatusCode, string(body))
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return fmt.Errorf("failed to decode response: %w", err)
	}

	if pid, ok := result["prompt_id"].(string); ok {
		fmt.Printf("Successfully queued generation! Prompt ID: %s\n", pid)
	} else {
		fmt.Println("Successfully queued generation!")
	}

	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func usage() {
	fmt.Fprint(os.Stderr, `superdoutor - manage positive/negative prompt duplets in sqlite

Usage:
  superdoutor init [flags]           Create ~/.superdoutor/ folder and database
  superdoutor create --positive P --negative N --imageid ID [--model M] [flags]
  superdoutor list [flags]
  superdoutor tui [flags]            Interactive TUI browser (alias: browse)
  superdoutor get --id ID [flags]
  superdoutor update --id ID [--positive P] [--negative N] [flags]
  superdoutor delete --id ID [flags]
  superdoutor generate --workflow PATH [--prompt-id ID | --positive P --negative N] [flags]
  superdoutor image copy --path PATH [--model M]   Copy an image to ~/.superdoutor/img (stores id)
  superdoutor image list                            List stored images

Flags:
  --imageid ID   Image id to link a duplet to (required for create)
  -d, --db PATH   Database path (default /superdoutor.db)
  -m, --model NAME  Model name for the prompt
  -s, --server URL ComfyUI server URL (default http://192.168.100.2:8188)
  -c, --client-id ID  ComfyUI client ID (default superdoutor-cli)
  -p, --pos-node ID   Positive prompt node ID (default 6)
  -n, --neg-node ID   Negative prompt node ID (default 7)
`)
}
