package appview

import (
	"testing"

	"Burrow/internal/mole"
)

func TestConvertHistoryPopulatedTestdata(t *testing.T) {
	h := mustHistory(t, "history.json")
	p := ConvertHistory(h)
	if len(p.Sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(p.Sessions))
	}
	s := p.Sessions[0]
	if s.Command != "clean --dry-run" || s.StartedAt != "2026-01-02 03:04:05" {
		t.Fatalf("session = %+v", s)
	}
	if s.OperationCount == nil || *s.OperationCount != 3 {
		t.Fatalf("operation_count = %v", s.OperationCount)
	}
	if s.Actions == nil {
		t.Fatal("actions nil")
	}
	if s.Actions.Removed == nil || *s.Actions.Removed != 1 ||
		s.Actions.Recycled == nil || *s.Actions.Recycled != 0 ||
		s.Actions.Uninstalled == nil || *s.Actions.Uninstalled != 0 {
		t.Fatalf("cleared counts = %+v", s.Actions)
	}
	if s.Actions.Skipped == nil || *s.Actions.Skipped != 1 {
		t.Fatalf("skipped = %v", s.Actions.Skipped)
	}
	// Sessions carry counts, never sizes.
	cleared := *s.Actions.Removed + *s.Actions.Recycled + *s.Actions.Uninstalled
	if cleared != 1 {
		t.Fatalf("items cleared = %d, want 1", cleared)
	}
}

func TestConvertHistoryNullsTestdata(t *testing.T) {
	h := mustHistory(t, "history-null.json")
	p := ConvertHistory(h)
	if len(p.Sessions) != 2 {
		t.Fatalf("sessions = %d, want 2", len(p.Sessions))
	}
	if p.Sessions[0].Actions != nil {
		t.Fatalf("null actions should stay nil, got %+v", p.Sessions[0].Actions)
	}
	if p.Sessions[0].OperationCount != nil {
		t.Fatalf("null operation_count should stay nil")
	}
	a := p.Sessions[1].Actions
	if a == nil {
		t.Fatal("second session actions nil")
	}
	if a.Removed != nil {
		t.Fatalf("null removed should stay nil, got %v", *a.Removed)
	}
	if a.Other == nil || *a.Other != 1 {
		t.Fatalf("other = %v", a.Other)
	}
	if a.Skipped != nil {
		t.Fatalf("missing skipped should stay nil, got %v", *a.Skipped)
	}
}

func TestConvertHistoryEmpty(t *testing.T) {
	// Shape of this PC's real output: empty arrays.
	h := mustEmptyHistory(t)
	p := ConvertHistory(h)
	if p.Sessions == nil || len(p.Sessions) != 0 {
		t.Fatalf("sessions = %#v, want empty non-nil slice", p.Sessions)
	}
	// Missing sessions field also yields an empty list, not nil.
	p2 := ConvertHistory(mustHistoryMissingSessions(t))
	if p2.Sessions == nil || len(p2.Sessions) != 0 {
		t.Fatalf("missing sessions = %#v", p2.Sessions)
	}
}

func mustEmptyHistory(t *testing.T) mole.History {
	t.Helper()
	h, err := mole.ParseHistory([]byte(`{"logs":{"operations":"C:\\Users\\demo\\x.log"},"limit":200,"sessions":[],"operations":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func mustHistoryMissingSessions(t *testing.T) mole.History {
	t.Helper()
	h, err := mole.ParseHistory([]byte(`{"limit":200}`))
	if err != nil {
		t.Fatal(err)
	}
	return h
}
