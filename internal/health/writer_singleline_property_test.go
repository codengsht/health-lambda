package health

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for the single-physical-line
// output guarantee of the Log Writer (WriteLine). It exercises Property 2 of
// the feature design.

// genStringWithControlChars generates a string that may contain embedded
// carriage-return and line-feed characters (as well as ordinary JSON-safe
// characters). WriteLine must JSON-escape these so they never appear as
// unescaped interior newlines in the emitted physical line.
func genStringWithControlChars() *rapid.Generator[string] {
	return rapid.Custom(func(t *rapid.T) string {
		rs := rapid.SliceOfN(
			rapid.SampledFrom([]rune{
				'\n', '\r', '\t', 'a', 'Z', '0', ' ', ':', '/', '-', '"', '\\', 'é',
			}),
			0, 40,
		).Draw(t, "runes")
		return string(rs)
	})
}

// genSuccessRecordWithControlChars builds a SuccessRecord whose string fields
// (message, and several aws_health text fields) may contain embedded CR/LF.
func genSuccessRecordWithControlChars() *rapid.Generator[SuccessRecord] {
	return rapid.Custom(func(t *rapid.T) SuccessRecord {
		latest := genStringWithControlChars().Draw(t, "latestDescription")
		return SuccessRecord{
			RecordType: "aws_health_public_issue",
			Message:    genStringWithControlChars().Draw(t, "message"),
			EventBridge: EventBridgeMeta{
				ID:               genStringWithControlChars().Draw(t, "ebID"),
				Source:           "aws.health",
				DetailType:       "AWS Health Event",
				ReceivingAccount: "123456789012",
				DeliveryRegion:   genStringWithControlChars().Draw(t, "deliveryRegion"),
				NotificationTime: genStringWithControlChars().Draw(t, "notificationTime"),
			},
			AWSHealth: AWSHealth{
				EventArn:                  genStringWithControlChars().Draw(t, "eventArn"),
				CommunicationID:           genStringWithControlChars().Draw(t, "communicationId"),
				Service:                   genStringWithControlChars().Draw(t, "service"),
				EventTypeCode:             genStringWithControlChars().Draw(t, "eventTypeCode"),
				EventTypeCategory:         genStringWithControlChars().Draw(t, "eventTypeCategory"),
				EventScopeCode:            genStringWithControlChars().Draw(t, "eventScopeCode"),
				StatusCode:                genStringWithControlChars().Draw(t, "statusCode"),
				StartTime:                 genStringWithControlChars().Draw(t, "startTime"),
				EventRegion:               genStringWithControlChars().Draw(t, "eventRegion"),
				LatestDescription:         &latest,
				DurationCalculationStatus: "not_final",
			},
		}
	})
}

// genFailureRecordWithControlChars builds a FailureRecord whose string fields
// (message, missing_or_invalid_fields, eventbridge diagnostics) may contain
// embedded CR/LF.
func genFailureRecordWithControlChars() *rapid.Generator[FailureRecord] {
	return rapid.Custom(func(t *rapid.T) FailureRecord {
		stage := rapid.SampledFrom([]string{"envelope_parse", "detail_parse", "validation"}).Draw(t, "stage")
		rec := FailureRecord{
			RecordType:   "aws_health_processing_failure",
			FailureStage: stage,
			Message:      genStringWithControlChars().Draw(t, "message"),
		}
		if stage != "envelope_parse" {
			rec.EventBridge = &EventBridgeMeta{
				ID:               genStringWithControlChars().Draw(t, "ebID"),
				Source:           genStringWithControlChars().Draw(t, "source"),
				DetailType:       genStringWithControlChars().Draw(t, "detailType"),
				ReceivingAccount: "123456789012",
				DeliveryRegion:   genStringWithControlChars().Draw(t, "deliveryRegion"),
				NotificationTime: genStringWithControlChars().Draw(t, "notificationTime"),
			}
		}
		if stage == "validation" {
			n := rapid.IntRange(1, 4).Draw(t, "nFields")
			fields := make([]string, 0, n)
			for range n {
				fields = append(fields, genStringWithControlChars().Draw(t, "field"))
			}
			rec.MissingOrInvalidFields = fields
		}
		return rec
	})
}

// assertSinglePhysicalLine writes record via WriteLine to a bytes.Buffer and
// asserts the single-physical-line invariant: the output ends with exactly one
// trailing '\n'; removing that single terminator leaves no interior '\n' or
// '\r' byte (they were JSON-escaped); and the trimmed content is valid JSON.
func assertSinglePhysicalLine(t *rapid.T, record any) {
	var buf bytes.Buffer
	if err := WriteLine(&buf, record); err != nil {
		t.Fatalf("WriteLine returned error: %v", err)
	}

	out := buf.Bytes()

	// Must end with exactly one trailing '\n'.
	if len(out) == 0 || out[len(out)-1] != '\n' {
		t.Fatalf("output does not end with a trailing newline: %q", out)
	}
	if len(out) >= 2 && out[len(out)-2] == '\n' {
		t.Fatalf("output ends with more than one trailing newline: %q", out)
	}

	// Removing the single trailing '\n' must leave no interior '\n' or '\r'.
	trimmed := out[:len(out)-1]
	if i := bytes.IndexByte(trimmed, '\n'); i >= 0 {
		t.Fatalf("interior unescaped newline at byte %d: %q", i, out)
	}
	if i := bytes.IndexByte(trimmed, '\r'); i >= 0 {
		t.Fatalf("interior unescaped carriage return at byte %d: %q", i, out)
	}

	// The trimmed content must be valid JSON (CR/LF were JSON-escaped, not
	// dropped or left raw).
	if !json.Valid(trimmed) {
		t.Fatalf("trimmed output is not valid JSON: %q", trimmed)
	}

	// Sanity: total newline count across the whole output is exactly one.
	if got := strings.Count(string(out), "\n"); got != 1 {
		t.Fatalf("expected exactly one newline in output, got %d: %q", got, out)
	}
}

// TestProperty2SinglePhysicalLine verifies that for any record produced by the
// handler (success or failure), including detail string fields containing
// embedded carriage-return or newline characters, the serialized stdout output
// is a single physical line with all CR/LF JSON-escaped and exactly one
// trailing line terminator.
//
// Feature: aws-health-event-lambda, Property 2: Output is always a single physical line
//
// Validates: Requirements 4.1
func TestProperty2SinglePhysicalLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		// Cover both a SuccessRecord and a FailureRecord in each iteration.
		success := genSuccessRecordWithControlChars().Draw(t, "successRecord")
		assertSinglePhysicalLine(t, success)

		failure := genFailureRecordWithControlChars().Draw(t, "failureRecord")
		assertSinglePhysicalLine(t, failure)
	})
}
