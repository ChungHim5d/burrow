// Package appview converts Mole's parsed output into the shapes Burrow's
// frontend draws, and holds the small pieces of state the interface needs
// (sticky network choice, short live graphs, disk drill-down tree).
//
// It never invents a value: anything Mole omitted or sent as null becomes a
// nil pointer, which the frontend shows as "Unknown".
package appview

import (
	"strings"

	"Burrow/internal/mole"
)

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }
func int64Ptr(v int64) *int64     { return &v }
func strPtr(v string) *string     { return &v }

func optFloat(o mole.Opt[float64]) *float64 {
	if !o.OK {
		return nil
	}
	v := o.Value
	return &v
}

func optInt(o mole.Opt[int]) *int {
	if !o.OK {
		return nil
	}
	v := o.Value
	return &v
}

// optStr returns a trimmed non-empty string pointer, or nil.
func optStr(o mole.Opt[string]) *string {
	if !o.OK {
		return nil
	}
	s := strings.TrimSpace(o.Value)
	if s == "" {
		return nil
	}
	return &s
}

// optText keeps the original string (not trimmed) but treats missing or blank
// as unknown.
func optText(o mole.Opt[string]) *string {
	if !o.OK || strings.TrimSpace(o.Value) == "" {
		return nil
	}
	v := o.Value
	return &v
}
