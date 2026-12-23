package mole

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
)

// HistoryLimit is the fixed limit used for mo history.
const HistoryLimit = 200

// History is the output of mo history --json --limit 200.
type History struct {
	Sessions   Opt[[]Session]   `json:"sessions"`
	Operations Opt[[]Operation] `json:"operations"`
	LogsPath   Opt[string]      `json:"logs_path"`
	Limit      Opt[int]         `json:"limit"`
}

// Session is one cleanup run in the history.
type Session struct {
	Command        Opt[string]         `json:"command"`
	RunID          Opt[string]         `json:"run_id"`
	StartedAt      Opt[string]         `json:"started_at"`
	OperationCount Opt[int]            `json:"operation_count"`
	Actions        Opt[HistoryActions] `json:"actions"`
}

// HistoryActions holds the action counts Mole 1.48.0 puts in each session
// (New-MoleHistorySession, lib/core/history.ps1). Unknown extra keys are
// ignored and missing or null counts are Unknown.
type HistoryActions struct {
	Removed     Opt[int] `json:"removed"`
	Recycled    Opt[int] `json:"recycled"`
	Uninstalled Opt[int] `json:"uninstalled"`
	Skipped     Opt[int] `json:"skipped"`
	Failed      Opt[int] `json:"failed"`
	Other       Opt[int] `json:"other"`
}

// Operation is one action inside a session.
type Operation struct {
	Timestamp Opt[string] `json:"timestamp"`
	Command   Opt[string] `json:"command"`
	RunID     Opt[string] `json:"run_id"`
	Action    Opt[string] `json:"action"`
	Path      Opt[string] `json:"path"`
	Detail    Opt[string] `json:"detail"`
}

type historyWire struct {
	Logs       json.RawMessage `json:"logs"`
	Limit      Opt[int]        `json:"limit"`
	Sessions   json.RawMessage `json:"sessions"`
	Operations json.RawMessage `json:"operations"`
}

type historyLogs struct {
	Operations Opt[string] `json:"operations"`
}

// History runs mo history --json --limit 200 and parses the result.
func (c *Client) History(ctx context.Context) (History, error) {
	out, err := c.run(ctx, "history", DefaultHistoryTimeout, "history", "--json", "--limit", itoa(HistoryLimit))
	if err != nil {
		return History{}, err
	}
	return ParseHistory(out)
}

// ParseHistory parses the JSON printed by mo history.
func ParseHistory(data []byte) (History, error) {
	const cmd = "history"
	var w historyWire
	if err := decodeObject(cmd, data, &w); err != nil {
		return History{}, err
	}
	var h History
	h.Limit = w.Limit
	if logs := trimJSON(w.Logs); len(logs) > 0 && !bytes.Equal(logs, []byte("null")) {
		if logs[0] != '{' {
			return History{}, parseErr(cmd, "field %q is not an object", "logs")
		}
		var l historyLogs
		if err := json.Unmarshal(logs, &l); err != nil {
			return History{}, parseErr(cmd, "field \"logs\": %v", err)
		}
		h.LogsPath = l.Operations
	}
	sessions, err := decodeOptionalArray[Session](cmd, "sessions", w.Sessions)
	if err != nil {
		return History{}, err
	}
	h.Sessions = sessions
	ops, err := decodeOptionalArray[Operation](cmd, "operations", w.Operations)
	if err != nil {
		return History{}, err
	}
	h.Operations = ops
	return h, nil
}

func itoa(i int) string { return fmt.Sprintf("%d", i) }
