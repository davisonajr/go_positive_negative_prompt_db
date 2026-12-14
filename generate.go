package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

// OutputItem is one extracted generated output (filename + view url).
type OutputItem struct {
	Filename string `json:"filename"`
	ViewURL  string `json:"view_url"`
}

// resolveServer: --server flag > SUPERDOUTOR_COMFYUI_SERVER env > default.
func resolveServer(flagServer, envServer string) string {
	if flagServer != "" {
		return flagServer
	}
	if envServer != "" {
		return envServer
	}
	return "http://127.0.0.1:8188"
}

func overrideHint(server string) string {
	return fmt.Sprintf("check ComfyUI is running at %s; override with --server <url> or SUPERDOUTOR_COMFYUI_SERVER=<url>", server)
}

// cmdGenerate queues a ComfyUI generation and optionally waits for completion.
func cmdGenerate(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("generate")
	workflow := fs.String("workflow", "", "path to workflow JSON file (API format) (required)")
	promptID := fs.Int64("prompt-id", 0, "prompt ID from the database")
	positive := fs.String("positive", "", "positive prompt (or --prompt-id)")
	negative := fs.String("negative", "", "negative prompt (or --prompt-id)")
	var model string
	fs.StringVar(&model, "model", "", "model name (accepted; not sent to ComfyUI)")
	fs.StringVar(&model, "m", "", "model name (alias)")
	var serverFlag string
	fs.StringVar(&serverFlag, "server", "", "ComfyUI server URL")
	fs.StringVar(&serverFlag, "s", "", "ComfyUI server URL (alias for --server)")
	timeoutVal := secondsDuration{d: 30 * time.Second}
	fs.Var(&timeoutVal, "timeout", "queue request timeout and --wait overall timeout in seconds (default 30)")
	waitFlag := fs.Bool("wait", false, "poll /history/{prompt_id} until complete/error/timeout")
	pollVal := secondsDuration{d: 2 * time.Second}
	fs.Var(&pollVal, "poll-interval", "seconds between history polls with --wait (default 2)")
	var posNode string
	fs.StringVar(&posNode, "pos-node", "6", "positive prompt node id in workflow JSON")
	fs.StringVar(&posNode, "p", "6", "positive prompt node id (alias for --pos-node)")
	var negNode string
	fs.StringVar(&negNode, "neg-node", "7", "negative prompt node id in workflow JSON")
	fs.StringVar(&negNode, "n", "7", "negative prompt node id (alias for --neg-node)")
	var clientID string
	fs.StringVar(&clientID, "client-id", "superdoutor-cli", "ComfyUI client id")
	fs.StringVar(&clientID, "c", "superdoutor-cli", "ComfyUI client id (alias)")
	var dbFlag string
	bindDBFlag(fs, &dbFlag)
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("generate", err)
	}
	if o := checkNoArgs("generate", rest); o != nil {
		return *o
	}
	if *workflow == "" {
		return errOutcome(validationErr("--workflow is required", "pass --workflow <path-to-workflow.json>", map[string]interface{}{"flag": "--workflow"}), guideNext())
	}
	if *promptID < 0 {
		return errOutcome(validationErr("--prompt-id must be positive", "pass --prompt-id <id from 'superdoutor list'>", nil), []NextAction{{Command: "superdoutor list", Why: "list prompts and take an id"}})
	}
	if timeoutVal.d < 0 || pollVal.d < 0 {
		return errOutcome(validationErr("--timeout and --poll-interval must not be negative", "pass non-negative seconds (defaults: --timeout 30, --poll-interval 2)", nil), guideNext())
	}
	resolvedServer := resolveServer(serverFlag, os.Getenv("SUPERDOUTOR_COMFYUI_SERVER"))

	positiveText, negativeText := *positive, *negative
	source := "inline"
	dbPath := ""
	if *promptID > 0 {
		h, failOpen := ctx.openExistingDB(dbFlag)
		if failOpen != nil {
			return *failOpen
		}
		dbPath = h.path
		p, gerr := Get(h.db, *promptID)
		h.Close()
		if gerr != nil {
			return outcomeFromErr(gerr, []NextAction{{Command: "superdoutor list", Why: "list prompts and take a valid id"}})
		}
		positiveText, negativeText = p.Positive, p.Negative
		source = "prompt_id"
	}
	if positiveText == "" || negativeText == "" {
		return errOutcome(validationErr("provide positive and negative prompts (or --prompt-id)", "pass --positive and --negative, or --prompt-id <id from 'superdoutor list'>", nil),
			[]NextAction{{Command: "superdoutor list", Why: "list prompts and take an id"}})
	}

	workflowBytes, err := os.ReadFile(*workflow)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errOutcome(notFoundErr(fmt.Sprintf("workflow file not found: %s", *workflow),
				"pass --workflow <existing workflow.json> (ComfyUI API format)",
				map[string]interface{}{"workflow": *workflow}), guideNext())
		}
		return errOutcome(runtimeErr("io", fmt.Sprintf("failed to read workflow %s: %v", *workflow, err), "check the workflow path or pass --workflow <path>", map[string]interface{}{"workflow": *workflow}, false), guideNext())
	}
	var workflowMap map[string]interface{}
	if err := json.Unmarshal(workflowBytes, &workflowMap); err != nil {
		return errOutcome(validationErr("failed to parse workflow JSON", "export the workflow in ComfyUI API format and pass it with --workflow", map[string]interface{}{"workflow": *workflow, "parse_error": err.Error()}), guideNext())
	}
	if workflowMap == nil {
		return errOutcome(validationErr("workflow JSON must be an object", "export the workflow in ComfyUI API format and pass it with --workflow", map[string]interface{}{"workflow": *workflow}), guideNext())
	}
	availableNodes := availableNodeIDs(workflowMap)
	nodeErr := func(nodeID, label string) Outcome {
		ei := notFoundErr(fmt.Sprintf("%s node '%s' not found in workflow", label, nodeID),
			fmt.Sprintf("available node ids with inputs: %s — pass --%s-node <id> from that list", strings.Join(availableNodes, ", "), labelShort(label)),
			map[string]interface{}{"available_nodes": availableNodes, "available_node_ids": availableNodes, "pos_node": posNode, "neg_node": negNode, "workflow": *workflow})
		return errOutcome(ei, guideNext())
	}
	posInputs, ok := nodeInputs(workflowMap, posNode)
	if !ok {
		return nodeErr(posNode, "positive")
	}
	negInputs, ok := nodeInputs(workflowMap, negNode)
	if !ok {
		return nodeErr(negNode, "negative")
	}
	posInputs["text"] = positiveText
	negInputs["text"] = negativeText

	payloadBytes, err := json.Marshal(map[string]interface{}{"prompt": workflowMap, "client_id": clientID})
	if err != nil {
		return errOutcome(runtimeErr("io", "failed to marshal payload: "+err.Error(), "", nil, false), guideNext())
	}

	clientTimeout := timeoutVal.d
	if clientTimeout <= 0 {
		clientTimeout = 30 * time.Second
	}
	queuedID, qerr := queueGenerate(resolvedServer, payloadBytes, clientTimeout)
	if qerr != nil {
		return errOutcome(qerr, []NextAction{{Command: fmt.Sprintf("curl -s %s/system_stats", strings.TrimRight(resolvedServer, "/")), Why: "probe the ComfyUI server"}, {Command: "superdoutor status", Why: "verify resolved defaults (server/db)"}})
	}

	baseData := func(status string) map[string]interface{} {
		m := map[string]interface{}{
			"queued_prompt_id": queuedID, "prompt_id": queuedID, "server": resolvedServer,
			"workflow": *workflow, "pos_node": posNode, "neg_node": negNode, "source": source, "status": status,
		}
		if dbPath != "" {
			m["db_path"] = dbPath
		}
		return m
	}
	historyAction := NextAction{Command: historyCurl(resolvedServer, queuedID), Why: "read the ComfyUI history entry for the queued prompt (do not re-run generate)"}

	if !*waitFlag {
		return Outcome{Data: baseData("queued"), NextActions: []NextAction{historyAction}}
	}

	status, outputs, nodeError, werr := waitGenerate(resolvedServer, queuedID, pollVal.d, timeoutVal.d)
	if werr != nil {
		// Transient/network poll failure: upstream, retryable. The prompt is
		// already queued — point at history, never at re-queueing.
		ei := upstreamErr(fmt.Sprintf("failed to poll ComfyUI history for prompt %s: %v", queuedID, werr),
			overrideHint(resolvedServer)+"; the generation is already queued — check its history, do not re-run generate",
			map[string]interface{}{"server": resolvedServer, "queued_prompt_id": queuedID, "prompt_id": queuedID}, true)
		return errOutcome(ei, []NextAction{historyAction})
	}
	switch status {
	case "error":
		ei := upstreamErr(fmt.Sprintf("generation failed for prompt %s", queuedID),
			fmt.Sprintf("ComfyUI reported an error for prompt %s; inspect the history entry and node error, fix the workflow/prompts, then queue again", queuedID),
			map[string]interface{}{"server": resolvedServer, "queued_prompt_id": queuedID, "prompt_id": queuedID, "node_error": nodeError}, false)
		return errOutcome(ei, []NextAction{historyAction})
	case "timeout":
		ei := &ErrorInfo{
			Code:      "upstream_timeout",
			Message:   fmt.Sprintf("generation timed out after %s (prompt %s)", timeoutVal.d, queuedID),
			Hint:      fmt.Sprintf("the generation is already queued at %s — check %s; do not re-run generate to check status (that queues a duplicate)", resolvedServer, historyCurl(resolvedServer, queuedID)),
			Retryable: true,
			Details:   map[string]interface{}{"server": resolvedServer, "queued_prompt_id": queuedID, "prompt_id": queuedID, "timeout_seconds": timeoutVal.d.Seconds()},
			ExitCode:  ExitRuntime,
		}
		return errOutcome(ei, []NextAction{historyAction})
	default: // complete
		data := baseData("complete")
		if outputs == nil {
			outputs = []OutputItem{}
		}
		data["outputs"] = outputs
		return Outcome{Data: data, NextActions: []NextAction{historyAction}}
	}
}

func labelShort(label string) string {
	if label == "positive" {
		return "pos"
	}
	return "neg"
}

func nodeInputs(workflow map[string]interface{}, id string) (map[string]interface{}, bool) {
	node, ok := workflow[id].(map[string]interface{})
	if !ok {
		return nil, false
	}
	inputs, ok := node["inputs"].(map[string]interface{})
	if !ok {
		return nil, false
	}
	return inputs, true
}

func availableNodeIDs(workflow map[string]interface{}) []string {
	ids := []string{}
	for id := range workflow {
		if _, ok := nodeInputs(workflow, id); ok {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// historyCurl builds the documented status-check command. Never re-queues.
func historyCurl(server, promptID string) string {
	return fmt.Sprintf("curl -s %s/history/%s", strings.TrimRight(server, "/"), promptID)
}

// queueGenerate POSTs the payload to ComfyUI /prompt and returns prompt_id.
func queueGenerate(server string, payload []byte, timeout time.Duration) (string, *ErrorInfo) {
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(server, "/")+"/prompt", bytes.NewReader(payload))
	if err != nil {
		return "", upstreamErr(fmt.Sprintf("failed to create request for ComfyUI at %s: %v", server, err), overrideHint(server), map[string]interface{}{"server": server}, false)
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return "", upstreamErr(fmt.Sprintf("failed to reach ComfyUI at %s: %v", server, err), overrideHint(server), map[string]interface{}{"server": server}, true)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retryable := resp.StatusCode >= 500
		details := map[string]interface{}{"server": server, "status_code": resp.StatusCode}
		if s := strings.TrimSpace(string(body)); s != "" {
			if len(s) > 500 {
				s = s[:500]
			}
			details["server_response"] = s
		}
		return "", upstreamErr(fmt.Sprintf("ComfyUI returned status %d", resp.StatusCode), overrideHint(server), details, retryable)
	}
	var result struct {
		PromptID json.RawMessage `json:"prompt_id"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", upstreamErr(fmt.Sprintf("failed to decode ComfyUI response from %s: %v", server, err), overrideHint(server), map[string]interface{}{"server": server}, false)
	}
	var pid string
	if len(result.PromptID) > 0 {
		var s string
		if err := json.Unmarshal(result.PromptID, &s); err == nil {
			pid = s
		} else {
			// Tolerate a numeric prompt_id from non-standard servers.
			pid = strings.TrimSpace(string(result.PromptID))
		}
	}
	if pid == "" || pid == "null" {
		return "", upstreamErr("queue response missing prompt_id", overrideHint(server), map[string]interface{}{"server": server}, false)
	}
	return pid, nil
}

// waitGenerate polls GET /history/{prompt_id} until complete/error/timeout.
// Returns status "complete"|"error"|"timeout"; err is non-nil only for
// transport/protocol failures while polling.
func waitGenerate(server, promptID string, pollInterval, timeout time.Duration) (string, []OutputItem, string, error) {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 30 * time.Second}
	for {
		status, outputs, nodeErr, perr := pollHistoryOnce(client, server, promptID)
		if perr != nil {
			return "error", nil, "", perr
		}
		switch status {
		case "complete":
			return "complete", outputs, nodeErr, nil
		case "error":
			return "error", nil, nodeErr, nil
		}
		// pending
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return "timeout", nil, "", nil
		}
		sleep := pollInterval
		if sleep > remaining {
			sleep = remaining
		}
		if sleep < 0 {
			sleep = 0
		}
		time.Sleep(sleep)
		if time.Now().After(deadline) {
			// One last poll at the deadline boundary is handled by the
			// loop-top poll on the next iteration only if time remains;
			// here we report timeout without an extra request.
			return "timeout", nil, "", nil
		}
	}
}

// pollHistoryOnce performs one GET /history/{id}. status is
// "complete"|"error"|"pending".
func pollHistoryOnce(client *http.Client, server, promptID string) (string, []OutputItem, string, error) {
	url := strings.TrimRight(server, "/") + "/history/" + url.PathEscape(promptID)
	resp, err := client.Get(url)
	if err != nil {
		return "", nil, "", fmt.Errorf("history request failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == http.StatusNotFound {
		// No history entry yet: the prompt is still pending.
		return "pending", nil, "", nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", nil, "", fmt.Errorf("history returned status %d", resp.StatusCode)
	}
	return parseHistory(body, promptID, server)
}

// unwrapHistory returns the per-prompt history entry from either the wrapped
// {prompt_id: entry} shape or an already-unwrapped entry. Nil when absent.
func unwrapHistory(root map[string]interface{}, promptID string) map[string]interface{} {
	if v, ok := root[promptID].(map[string]interface{}); ok {
		return v
	}
	if _, hasStatus := root["status"]; hasStatus {
		return root
	}
	if _, hasOutputs := root["outputs"]; hasOutputs {
		return root
	}
	// Single-entry wrapped shape under any key.
	if len(root) == 1 {
		for _, v := range root {
			if m, ok := v.(map[string]interface{}); ok {
				if _, hasStatus := m["status"]; hasStatus {
					return m
				}
				if _, hasOutputs := m["outputs"]; hasOutputs {
					return m
				}
			}
		}
	}
	return nil
}

func parseHistory(body []byte, promptID, server string) (string, []OutputItem, string, error) {
	var root map[string]interface{}
	if err := json.Unmarshal(body, &root); err != nil {
		return "", nil, "", fmt.Errorf("failed to parse history entry: %w", err)
	}
	entry := unwrapHistory(root, promptID)
	if entry == nil {
		return "pending", nil, "", nil
	}
	statusStr, nodeErr := historyStatus(entry)
	switch strings.ToLower(strings.TrimSpace(statusStr)) {
	case "success", "complete", "completed":
		return "complete", parseHistoryOutputs(entry, server), nodeErr, nil
	case "error", "failed":
		return "error", nil, nodeErr, nil
	default:
		// No status_str yet but outputs present -> treat as complete.
		if _, hasOutputs := entry["outputs"]; hasOutputs && statusStr == "" {
			return "complete", parseHistoryOutputs(entry, server), nodeErr, nil
		}
		return "pending", nil, nodeErr, nil
	}
}

// historyStatus extracts (status_str, node error detail) from an entry.
func historyStatus(entry map[string]interface{}) (string, string) {
	status, _ := entry["status"].(map[string]interface{})
	if status == nil {
		return "", ""
	}
	statusStr, _ := status["status_str"].(string)
	nodeErr := ""
	// ComfyUI execution_error messages carry the failing node detail.
	if msgs, ok := status["messages"].([]interface{}); ok {
		for _, m := range msgs {
			pair, ok := m.([]interface{})
			if !ok || len(pair) < 2 {
				continue
			}
			kind, _ := pair[0].(string)
			if kind == "execution_error" {
				nodeErr = fmt.Sprintf("%v", pair[1])
				break
			}
		}
	}
	if nodeErr == "" {
		if ne, ok := status["node_errors"].([]interface{}); ok && len(ne) > 0 {
			nodeErr = fmt.Sprintf("%v", ne[0])
		}
	}
	if nodeErr == "" {
		if v, ok := status["error"]; ok && v != nil {
			nodeErr = fmt.Sprintf("%v", v)
		}
	}
	return statusStr, nodeErr
}

// parseHistoryOutputs collects every images[].filename under entry outputs,
// handling the real ComfyUI shape outputs{node:{images:[...]}} as well as
// array variants. Node keys are visited in sorted order for determinism.
func parseHistoryOutputs(entry map[string]interface{}, server string) []OutputItem {
	items := []OutputItem{}
	raw, ok := entry["outputs"]
	if !ok {
		return items
	}
	collectImages(raw, server, &items)
	return items
}

func collectImages(node interface{}, server string, items *[]OutputItem) {
	switch v := node.(type) {
	case map[string]interface{}:
		if imgs, ok := v["images"].([]interface{}); ok {
			for _, im := range imgs {
				m, ok := im.(map[string]interface{})
				if !ok {
					continue
				}
				filename, _ := m["filename"].(string)
				if filename == "" {
					continue
				}
				// Contract format: <server>/view?filename=<...>
				vu := strings.TrimRight(server, "/") + "/view?filename=" + url.QueryEscape(filename)
				*items = append(*items, OutputItem{Filename: filename, ViewURL: vu})
			}
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			if k != "images" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			collectImages(v[k], server, items)
		}
	case []interface{}:
		for _, el := range v {
			collectImages(el, server, items)
		}
	}
}
