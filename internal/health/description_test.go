package health

import (
	"encoding/json"
	"testing"
)

// TestSelectLatestDescription covers the description-selector edge cases with
// table-driven unit tests (Req 4.8). It complements the property test in
// description_property_test.go by pinning down concrete examples: the en_US
// preference, fallback to the first non-empty entry, skipping en_US entries
// with an empty latestDescription, and the tolerant "dropped" cases (empty
// array, non-array input, absent/null).
func TestSelectLatestDescription(t *testing.T) {
	tests := []struct {
		name    string
		raw     json.RawMessage
		wantVal string
		wantOK  bool
	}{
		{
			name:    "en_US preferred over other locales",
			raw:     json.RawMessage(`[{"language":"ja_JP","latestDescription":"日本語"},{"language":"en_US","latestDescription":"English update"},{"language":"fr_FR","latestDescription":"Français"}]`),
			wantVal: "English update",
			wantOK:  true,
		},
		{
			name:    "no en_US entry falls back to first non-empty",
			raw:     json.RawMessage(`[{"language":"ja_JP","latestDescription":"first non-empty"},{"language":"fr_FR","latestDescription":"second"}]`),
			wantVal: "first non-empty",
			wantOK:  true,
		},
		{
			name:    "en_US entry with empty latestDescription is skipped for fallback",
			raw:     json.RawMessage(`[{"language":"en_US","latestDescription":""},{"language":"de_DE","latestDescription":"German fallback"}]`),
			wantVal: "German fallback",
			wantOK:  true,
		},
		{
			name:    "prefers later non-empty en_US over earlier empty en_US",
			raw:     json.RawMessage(`[{"language":"en_US","latestDescription":""},{"language":"en_US","latestDescription":"second en_US"}]`),
			wantVal: "second en_US",
			wantOK:  true,
		},
		{
			name:    "empty eventDescription array yields no selection",
			raw:     json.RawMessage(`[]`),
			wantVal: "",
			wantOK:  false,
		},
		{
			name:    "all entries empty yields no selection",
			raw:     json.RawMessage(`[{"language":"en_US","latestDescription":""},{"language":"fr_FR","latestDescription":""}]`),
			wantVal: "",
			wantOK:  false,
		},
		{
			name:    "non-array JSON object is dropped",
			raw:     json.RawMessage(`{"language":"en_US","latestDescription":"x"}`),
			wantVal: "",
			wantOK:  false,
		},
		{
			name:    "non-array JSON string is dropped",
			raw:     json.RawMessage(`"just a string"`),
			wantVal: "",
			wantOK:  false,
		},
		{
			name:    "non-array JSON number is dropped",
			raw:     json.RawMessage(`42`),
			wantVal: "",
			wantOK:  false,
		},
		{
			name:    "absent field (nil raw) is dropped",
			raw:     nil,
			wantVal: "",
			wantOK:  false,
		},
		{
			name:    "empty raw message is dropped",
			raw:     json.RawMessage(""),
			wantVal: "",
			wantOK:  false,
		},
		{
			name:    "JSON null is dropped",
			raw:     json.RawMessage("null"),
			wantVal: "",
			wantOK:  false,
		},
		{
			name:    "malformed JSON is dropped",
			raw:     json.RawMessage(`[{"language":"en_US",`),
			wantVal: "",
			wantOK:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotVal, gotOK := SelectLatestDescription(tt.raw)
			if gotOK != tt.wantOK {
				t.Errorf("SelectLatestDescription() ok = %v, want %v", gotOK, tt.wantOK)
			}
			if gotVal != tt.wantVal {
				t.Errorf("SelectLatestDescription() value = %q, want %q", gotVal, tt.wantVal)
			}
		})
	}
}
