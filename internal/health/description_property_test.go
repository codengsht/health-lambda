package health

import (
	"encoding/json"
	"fmt"
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for the Description Selector
// (SelectLatestDescription). It exercises Property 9 of the feature design.

// refEntry mirrors a single {language, latestDescription} entry for the
// independent reference selection implementation.
type refEntry struct {
	language          string
	latestDescription string
}

// referenceSelectLatestDescription is an independent re-implementation of the
// Req 4.8 selection rule, written separately from the production code so the
// property test cross-checks behavior rather than restating the implementation:
//
//   - first entry with language == "en_US" and a non-empty latestDescription;
//     otherwise
//   - first entry with any non-empty latestDescription;
//     otherwise ("", false).
func referenceSelectLatestDescription(entries []refEntry) (string, bool) {
	for _, e := range entries {
		if e.language == "en_US" && e.latestDescription != "" {
			return e.latestDescription, true
		}
	}
	for _, e := range entries {
		if e.latestDescription != "" {
			return e.latestDescription, true
		}
	}
	return "", false
}

// genDescLanguage draws a language value covering en_US, other locales, and the
// empty string so both the preferred (en_US) and fallback selection paths are
// exercised.
func genDescLanguage() *rapid.Generator[string] {
	return rapid.SampledFrom([]string{"en_US", "ja_JP", "fr_FR", "de_DE", ""})
}

// genDescText draws a latestDescription value that is either empty or a
// non-empty JSON-safe string, so entries vary between "skippable" (empty) and
// selectable (non-empty).
func genDescText() *rapid.Generator[string] {
	return rapid.OneOf(
		rapid.Just(""),
		GenNonEmptyString(),
	)
}

// TestProperty9DescriptionSelection verifies the description selection rule
// against an independent reference implementation across randomized
// eventDescription arrays, and confirms absent/empty/non-array inputs yield
// ("", false).
//
// Feature: aws-health-event-lambda, Property 9: Description selection rule
//
// Validates: Requirements 4.8
func TestProperty9DescriptionSelection(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		// Draw a random array of {language, latestDescription} entries with
		// varying languages (including en_US) and empty / non-empty texts.
		n := rapid.IntRange(0, 6).Draw(t, "numEntries")
		entries := make([]refEntry, 0, n)
		arr := make([]any, 0, n)
		for i := 0; i < n; i++ {
			lang := genDescLanguage().Draw(t, fmt.Sprintf("lang%d", i))
			desc := genDescText().Draw(t, fmt.Sprintf("desc%d", i))
			entries = append(entries, refEntry{language: lang, latestDescription: desc})
			arr = append(arr, map[string]any{
				"language":          lang,
				"latestDescription": desc,
			})
		}

		raw, err := json.Marshal(arr)
		if err != nil {
			t.Fatalf("failed to marshal eventDescription array: %v", err)
		}

		gotVal, gotOK := SelectLatestDescription(raw)
		wantVal, wantOK := referenceSelectLatestDescription(entries)

		if gotOK != wantOK {
			t.Fatalf("selection presence mismatch: got ok=%v, want ok=%v (entries=%v)", gotOK, wantOK, entries)
		}
		if gotVal != wantVal {
			t.Fatalf("selected value mismatch: got %q, want %q (entries=%v)", gotVal, wantVal, entries)
		}
	})
}

// TestProperty9DescriptionAbsentEmptyOrNonArray verifies that absent, empty,
// or non-array (schema-incompatible) eventDescription inputs are dropped
// tolerantly and yield ("", false) — the "omitted when none exists" clause of
// Property 9.
//
// Feature: aws-health-event-lambda, Property 9: Description selection rule
//
// Validates: Requirements 4.8
func TestProperty9DescriptionAbsentEmptyOrNonArray(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := rapid.OneOf(
			// Absent field: zero-length raw message.
			rapid.Just(json.RawMessage(nil)),
			rapid.Just(json.RawMessage("")),
			// JSON null.
			rapid.Just(json.RawMessage("null")),
			// Empty array (no entries -> nothing to select).
			rapid.Just(json.RawMessage("[]")),
			// Non-array JSON types (schema-incompatible -> dropped).
			rapid.Custom(func(t *rapid.T) json.RawMessage {
				return json.RawMessage(fmt.Sprintf("%q", GenNonEmptyString().Draw(t, "str")))
			}),
			rapid.Custom(func(t *rapid.T) json.RawMessage {
				return json.RawMessage(fmt.Sprintf("%d", rapid.IntRange(-1000, 1000).Draw(t, "num")))
			}),
			rapid.Just(json.RawMessage("true")),
			rapid.Just(json.RawMessage(`{"language":"en_US","latestDescription":"x"}`)),
		).Draw(t, "raw")

		gotVal, gotOK := SelectLatestDescription(raw)
		if gotOK || gotVal != "" {
			t.Fatalf("expected (\"\", false) for absent/empty/non-array input %q, got (%q, %v)", string(raw), gotVal, gotOK)
		}
	})
}
