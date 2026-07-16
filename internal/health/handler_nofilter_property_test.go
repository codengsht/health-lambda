package health

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"pgregory.net/rapid"
)

// This file holds the handler-level property test for no-filtering / no-dedup
// (Property 3). It reuses the shared handler test seams and generators defined
// in handler_test.go (withHandlerSeams, GenValidEvent) and MUST NOT redefine
// them.

// TestProperty3EveryValidEventProducesSuccessLog verifies that the handler
// performs no filtering and no deduplication: for any valid event — regardless
// of its service, region, or event type — processing it N times with the SAME
// raw payload (identical eventArn/communicationId) produces exactly N success
// logs. Every invocation returns a nil error, and every emitted line is a
// success record (record_type == "aws_health_public_issue"). This proves no
// valid event is discarded, filtered, or deduplicated across repeated identical
// events, and that service/region/type variation never causes filtering.
//
// Feature: aws-health-event-lambda, Property 3: Every parseable, valid event produces a success log
//
// Validates: Requirements 1.3, 1.4
func TestProperty3EveryValidEventProducesSuccessLog(t *testing.T) {
	seams, restore := withHandlerSeams()
	defer restore()

	rapid.Check(t, func(t *rapid.T) {
		// A valid event whose service/region/event type/etc. are randomized by
		// the generator, exercising the no-filtering guarantee across the input
		// space (Req 1.3).
		ev := GenValidEvent().Draw(t, "validEvent")

		// The SAME raw payload is reused for every repeat so eventArn and
		// communicationId are identical across invocations — the exact
		// condition under which deduplication would discard events if it
		// existed (Req 1.4).
		raw := ev.Raw()

		// Repeat count N in [1,5].
		n := rapid.IntRange(1, 5).Draw(t, "repeatCount")

		// Reset the captured output so the assertion measures exactly this
		// event's N invocations.
		seams.buf.Reset()

		for i := 0; i < n; i++ {
			if err := Handler(context.Background(), raw); err != nil {
				t.Fatalf("invocation %d/%d returned non-nil error for valid event: %v; raw=%q",
					i+1, n, err, raw)
			}
		}

		out := seams.buf.Bytes()

		// N invocations produce exactly N physical lines (N newline
		// terminators, one per success log).
		if got := bytes.Count(out, []byte{'\n'}); got != n {
			t.Fatalf("expected exactly %d newline-terminated lines, got %d; output=%q raw=%q",
				n, got, out, raw)
		}

		// The output must end with a trailing newline (no partial final line).
		if len(out) == 0 || out[len(out)-1] != '\n' {
			t.Fatalf("output does not end with a trailing newline; output=%q raw=%q", out, raw)
		}

		// Every physical line must be a success record.
		lines := bytes.Split(bytes.TrimSuffix(out, []byte{'\n'}), []byte{'\n'})
		if len(lines) != n {
			t.Fatalf("expected %d success lines after split, got %d; output=%q raw=%q",
				n, len(lines), out, raw)
		}
		for i, line := range lines {
			var rec struct {
				RecordType string `json:"record_type"`
			}
			if err := json.Unmarshal(line, &rec); err != nil {
				t.Fatalf("line %d/%d is not valid JSON: %v; line=%q raw=%q",
					i+1, n, err, line, raw)
			}
			if rec.RecordType != recordTypeSuccess {
				t.Fatalf("line %d/%d record_type = %q, want %q (success record); line=%q raw=%q",
					i+1, n, rec.RecordType, recordTypeSuccess, line, raw)
			}
		}
	})
}
