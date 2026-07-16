package health

import (
	"testing"
	"time"

	"pgregory.net/rapid"
)

// TestProperty19TimestampParserRoundTripsAWSFormat verifies the timestamp
// parser's round-trip and failure behavior.
//
// Feature: aws-health-event-lambda, Property 19: Timestamp parser round-trips AWS format
//
// For any time formatted with Health_Event_Time_Format, ParseHealthTime returns
// success and a time equal (to whole-second precision) to the original; for any
// string not conforming to the format it returns failure without panicking.
//
// Validates: Requirements 5.2, 6.1
func TestProperty19TimestampParserRoundTripsAWSFormat(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		// Conforming path: a time formatted with HealthEventTimeFormat must
		// parse successfully and round-trip to whole-second precision.
		conforming := GenConformingTimestamp().Draw(t, "conforming")
		got, ok := ParseHealthTime(conforming)
		if !ok {
			t.Fatalf("ParseHealthTime(%q) returned failure for a conforming timestamp", conforming)
		}
		// The original time (whole-second precision) is recoverable by
		// re-formatting: parsing then re-formatting must yield the same string.
		if reformatted := got.Format(HealthEventTimeFormat); reformatted != conforming {
			t.Fatalf("round-trip mismatch: input=%q parsed-reformatted=%q", conforming, reformatted)
		}

		// Non-conforming path: any string that does not conform to the format
		// must return failure (and, per ParseHealthTime's contract, the zero
		// time) without panicking.
		nonConforming := GenNonConformingTimestamp().Draw(t, "nonConforming")
		zero, ok := ParseHealthTime(nonConforming)
		if ok {
			t.Fatalf("ParseHealthTime(%q) returned success for a non-conforming timestamp", nonConforming)
		}
		if !zero.IsZero() {
			t.Fatalf("ParseHealthTime(%q) failure returned non-zero time %v", nonConforming, zero)
		}
	})
}

// TestProperty19RoundTripEqualsWholeSecondOriginal complements the string
// round-trip with a direct time-equality check: generating a time at
// whole-second precision, formatting it, and parsing it back yields an equal
// time.
//
// Feature: aws-health-event-lambda, Property 19: Timestamp parser round-trips AWS format
//
// Validates: Requirements 5.2, 6.1
func TestProperty19RoundTripEqualsWholeSecondOriginal(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		secs := rapid.Int64Range(tsRangeStart, tsRangeEnd).Draw(t, "epochSecs")
		original := time.Unix(secs, 0).UTC()

		formatted := original.Format(HealthEventTimeFormat)
		parsed, ok := ParseHealthTime(formatted)
		if !ok {
			t.Fatalf("ParseHealthTime(%q) failed for formatted whole-second time", formatted)
		}
		if !parsed.Equal(original) {
			t.Fatalf("whole-second round-trip mismatch: original=%v parsed=%v", original, parsed)
		}
	})
}
