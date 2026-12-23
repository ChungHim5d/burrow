package appview

import (
	"strings"

	"Burrow/internal/mole"
)

// HistoryActions mirrors Mole's per-session action counts. Missing or null
// counts are nil (Unknown).
type HistoryActions struct {
	Removed     *int `json:"removed"`
	Recycled    *int `json:"recycled"`
	Uninstalled *int `json:"uninstalled"`
	Skipped     *int `json:"skipped"`
	Failed      *int `json:"failed"`
	Other       *int `json:"other"`
}

// HistorySession is one cleanup run. Mole stores counts, not sizes.
type HistorySession struct {
	Command        string          `json:"command"`
	StartedAt      string          `json:"started_at"`
	OperationCount *int            `json:"operation_count"`
	Actions        *HistoryActions `json:"actions"`
}

// HistoryPayload is the converted mo history output.
type HistoryPayload struct {
	Sessions []HistorySession `json:"sessions"`
}

// ConvertHistory converts Mole's history. When there are no sessions the
// slice is empty (not nil) and the frontend shows the empty state.
func ConvertHistory(h mole.History) HistoryPayload {
	p := HistoryPayload{Sessions: make([]HistorySession, 0)}
	if !h.Sessions.OK {
		return p
	}
	for _, s := range h.Sessions.Value {
		hs := HistorySession{
			Command:   mole.Unknown,
			StartedAt: mole.Unknown,
		}
		if s.Command.OK && strings.TrimSpace(s.Command.Value) != "" {
			hs.Command = s.Command.Value
		}
		if s.StartedAt.OK && strings.TrimSpace(s.StartedAt.Value) != "" {
			hs.StartedAt = s.StartedAt.Value
		}
		if s.OperationCount.OK {
			v := s.OperationCount.Value
			hs.OperationCount = &v
		}
		if s.Actions.OK {
			a := s.Actions.Value
			hs.Actions = &HistoryActions{
				Removed:     optInt(a.Removed),
				Recycled:    optInt(a.Recycled),
				Uninstalled: optInt(a.Uninstalled),
				Skipped:     optInt(a.Skipped),
				Failed:      optInt(a.Failed),
				Other:       optInt(a.Other),
			}
		}
		p.Sessions = append(p.Sessions, hs)
	}
	return p
}
