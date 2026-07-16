package health

import (
	"testing"
	"time"
)

// TestParseHealthTime exercises ParseHealthTime with concrete AWS-format
// timestamps, the empty string, and a range of malformed strings.
//
// Validates: Requirements 5.2
func TestParseHealthTime(t *testing.T) {
	tests := []struct {
		name  string
		input string
		ok    bool
	}{
		// Concrete valid AWS Health-style timestamps. AWS Health delivers
		// startTime/endTime using HealthEventTimeFormat
		// ("Mon, 2 Jan 2006 15:04:05 MST").
		{name: "layout reference value", input: "Mon, 2 Jan 2006 15:04:05 MST", ok: true},
		{name: "realistic GMT value", input: "Wed, 31 Oct 2018 03:56:40 GMT", ok: true},
		{name: "realistic UTC value", input: "Tue, 24 Jan 2023 14:05:59 UTC", ok: true},
		{name: "single-digit day", input: "Fri, 5 Jul 2019 09:00:00 UTC", ok: true},
		{name: "midnight", input: "Sun, 1 Jan 2017 00:00:00 UTC", ok: true},

		// Empty string must not parse.
		{name: "empty string", input: "", ok: false},

		// Malformed strings must not parse (and must not panic).
		{name: "plain words", input: "not a timestamp", ok: false},
		{name: "iso 8601", input: "2023-01-24T14:05:59Z", ok: false},
		{name: "missing weekday", input: "24 Jan 2023 14:05:59 UTC", ok: false},
		{name: "missing timezone", input: "Tue, 24 Jan 2023 14:05:59", ok: false},
		{name: "missing seconds", input: "Tue, 24 Jan 2023 14:05 UTC", ok: false},
		{name: "wrong weekday separator", input: "Tue 24 Jan 2023 14:05:59 UTC", ok: false},
		{name: "numeric month", input: "Tue, 24 01 2023 14:05:59 UTC", ok: false},
		{name: "two-digit year", input: "Tue, 24 Jan 23 14:05:59 UTC", ok: false},
		{name: "trailing garbage", input: "Wed, 31 Oct 2018 03:56:40 GMT extra", ok: false},
		{name: "whitespace only", input: "   ", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseHealthTime(tt.input)
			if ok != tt.ok {
				t.Fatalf("ParseHealthTime(%q) ok = %v, want %v", tt.input, ok, tt.ok)
			}

			if !tt.ok {
				// On failure the contract guarantees the zero time.
				if !got.IsZero() {
					t.Fatalf("ParseHealthTime(%q) failure returned non-zero time %v", tt.input, got)
				}
				return
			}

			// On success, re-formatting must reproduce the original string,
			// confirming the parsed value matches the input to whole-second
			// precision.
			if reformatted := got.Format(HealthEventTimeFormat); reformatted != tt.input {
				t.Fatalf("ParseHealthTime(%q) round-trip mismatch: got %q", tt.input, reformatted)
			}
		})
	}
}

// TestParseHealthTimeParsedValue asserts the concrete field-by-field value of a
// parsed AWS-format timestamp, not just that parsing succeeded.
//
// Validates: Requirements 5.2
func TestParseHealthTimeParsedValue(t *testing.T) {
	const input = "Wed, 31 Oct 2018 03:56:40 GMT"

	got, ok := ParseHealthTime(input)
	if !ok {
		t.Fatalf("ParseHealthTime(%q) returned failure, want success", input)
	}

	if y := got.Year(); y != 2018 {
		t.Errorf("Year = %d, want 2018", y)
	}
	if m := got.Month(); m != time.October {
		t.Errorf("Month = %v, want October", m)
	}
	if d := got.Day(); d != 31 {
		t.Errorf("Day = %d, want 31", d)
	}
	if h := got.Hour(); h != 3 {
		t.Errorf("Hour = %d, want 3", h)
	}
	if min := got.Minute(); min != 56 {
		t.Errorf("Minute = %d, want 56", min)
	}
	if s := got.Second(); s != 40 {
		t.Errorf("Second = %d, want 40", s)
	}
	if wd := got.Weekday(); wd != time.Wednesday {
		t.Errorf("Weekday = %v, want Wednesday", wd)
	}
	if name, _ := got.Zone(); name != "GMT" {
		t.Errorf("Zone name = %q, want %q", name, "GMT")
	}
}
