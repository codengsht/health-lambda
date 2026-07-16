package health

import (
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for the duration presence
// invariant of the Duration Calculator (ComputeDuration). It exercises
// Property 12 of the feature design.

// durationCase is a generated (statusCode, startTime, endTime) triple fed to
// ComputeDuration.
type durationCase struct {
	status string
	start  string
	end    string
}

// genDurationTimestamp draws a timestamp string spanning the full input space
// the duration calculator must tolerate: conforming (parseable), non-conforming
// (unparseable), and absent-as-empty-string.
func genDurationTimestamp() *rapid.Generator[string] {
	return rapid.OneOf(
		GenConformingTimestamp(),
		GenNonConformingTimestamp(),
		rapid.Just(""),
	)
}

// genDurationCase draws a (status, start, end) triple across scenarios chosen to
// exercise every branch of the presence invariant: the closed+ordered path that
// must yield a value, the closed+unordered/missing/invalid paths that must not,
// and arbitrary status/timestamp combinations.
func genDurationCase() *rapid.Generator[durationCase] {
	return rapid.OneOf(
		// closed + guaranteed ordered conforming pair (present expected).
		rapid.Custom(func(t *rapid.T) durationCase {
			p := GenOrderedTimePair().Draw(t, "orderedPair")
			return durationCase{status: "closed", start: p.Start, end: p.End}
		}),
		// closed + possibly-unordered conforming pair (present iff end >= start).
		rapid.Custom(func(t *rapid.T) durationCase {
			p := GenTimePair().Draw(t, "timePair")
			return durationCase{status: "closed", start: p.Start, end: p.End}
		}),
		// closed + arbitrary start/end (conforming, non-conforming, or empty).
		rapid.Custom(func(t *rapid.T) durationCase {
			return durationCase{
				status: "closed",
				start:  genDurationTimestamp().Draw(t, "closedStart"),
				end:    genDurationTimestamp().Draw(t, "closedEnd"),
			}
		}),
		// arbitrary status (closed/open/upcoming/empty/other) + arbitrary times.
		rapid.Custom(func(t *rapid.T) durationCase {
			return durationCase{
				status: GenStatusCode().Draw(t, "status"),
				start:  genDurationTimestamp().Draw(t, "start"),
				end:    genDurationTimestamp().Draw(t, "end"),
			}
		}),
	)
}

// TestProperty12DurationPresenceInvariant verifies that ComputeDuration includes
// duration_seconds if and only if statusCode == "closed" and both timestamps are
// present, parseable under Health_Event_Time_Format, and endTime >= startTime;
// and that when present the value equals endTime - startTime in whole seconds.
//
// Feature: aws-health-event-lambda, Property 12: Duration presence invariant
//
// Validates: Requirements 6.1
func TestProperty12DurationPresenceInvariant(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		c := genDurationCase().Draw(t, "case")

		got := ComputeDuration(c.status, c.start, c.end)

		// Independently derive whether duration_seconds must be present:
		// closed status, both timestamps parseable (parseability subsumes
		// non-empty presence), and end not before start.
		start, startOK := ParseHealthTime(c.start)
		end, endOK := ParseHealthTime(c.end)
		wantPresent := c.status == "closed" && startOK && endOK && !end.Before(start)

		if wantPresent {
			if got.Seconds == nil {
				t.Fatalf("expected duration_seconds present for status=%q start=%q end=%q, got nil (status=%q)",
					c.status, c.start, c.end, got.Status)
			}
			wantSeconds := int64(end.Sub(start).Seconds())
			if *got.Seconds != wantSeconds {
				t.Fatalf("duration_seconds mismatch for start=%q end=%q: got %d, want %d",
					c.start, c.end, *got.Seconds, wantSeconds)
			}
		} else if got.Seconds != nil {
			t.Fatalf("expected duration_seconds absent for status=%q start=%q end=%q, got %d (status=%q)",
				c.status, c.start, c.end, *got.Seconds, got.Status)
		}
	})
}
