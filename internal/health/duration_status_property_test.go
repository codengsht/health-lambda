package health

import (
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for the duration status
// classification of the Duration Calculator (ComputeDuration). It exercises
// Property 13 of the feature design.
//
// It reuses the shared (statusCode, startTime, endTime) generator defined in
// duration_presence_property_test.go (genDurationCase / genDurationTimestamp),
// which already spans every branch: closed with ordered/unordered/missing/
// invalid endTime, open/upcoming, empty, and arbitrary status values.

// allowedDurationStatuses is the exhaustive set of the six status values
// ComputeDuration may assign (Req 6.2-6.6, 6.1). No other value is permitted,
// and the value is never empty.
var allowedDurationStatuses = map[string]bool{
	durationStatusCalculated:       true,
	durationStatusMissingEndTime:   true,
	durationStatusInvalidEndTime:   true,
	durationStatusNegativeDuration: true,
	durationStatusNotFinal:         true,
	durationStatusUnsupported:      true,
}

// referenceDurationStatus independently derives the expected
// duration_calculation_status from (statusCode, startTime, endTime), mirroring
// the design decision table (Req 6.2-6.6) without reusing ComputeDuration's
// control flow. It is intentionally written as an explicit branch cascade so a
// regression in ComputeDuration is caught rather than masked.
func referenceDurationStatus(statusCode, startTime, endTime string) string {
	switch statusCode {
	case "closed":
		// Closed with absent/null endTime (rendered as empty string).
		if endTime == "" {
			return durationStatusMissingEndTime
		}
		// Closed with a present but unparseable endTime.
		end, endOK := ParseHealthTime(endTime)
		if !endOK {
			return durationStatusInvalidEndTime
		}
		// Closed with parseable endTime but a non-well-ordered interval
		// (endTime earlier than startTime, or startTime not parseable so the
		// ordering endTime >= startTime cannot be satisfied).
		start, startOK := ParseHealthTime(startTime)
		if !startOK || end.Before(start) {
			return durationStatusNegativeDuration
		}
		// Closed with a valid, ordered pair.
		return durationStatusCalculated
	case "open", "upcoming":
		return durationStatusNotFinal
	default:
		// Any other value, including the empty string.
		return durationStatusUnsupported
	}
}

// TestProperty13DurationStatusClassification verifies that
// duration_calculation_status is classified exactly per the design decision
// table across all statusCode / timestamp combinations, that an independent
// reference derives the identical status, and that a result is always produced
// with a Status drawn from the six allowed values (never empty, event never
// discarded on status).
//
// Feature: aws-health-event-lambda, Property 13: Duration status classification
//
// Validates: Requirements 6.2, 6.3, 6.4, 6.5, 6.6
func TestProperty13DurationStatusClassification(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		c := genDurationCase().Draw(t, "case")

		got := ComputeDuration(c.status, c.start, c.end)

		// A result is always produced with a valid, non-empty status.
		if got.Status == "" {
			t.Fatalf("empty duration_calculation_status for status=%q start=%q end=%q",
				c.status, c.start, c.end)
		}
		if !allowedDurationStatuses[got.Status] {
			t.Fatalf("unexpected duration_calculation_status %q for status=%q start=%q end=%q",
				got.Status, c.status, c.start, c.end)
		}

		// The status matches the independent reference classification.
		want := referenceDurationStatus(c.status, c.start, c.end)
		if got.Status != want {
			t.Fatalf("duration_calculation_status mismatch for status=%q start=%q end=%q: got %q, want %q",
				c.status, c.start, c.end, got.Status, want)
		}
	})
}
