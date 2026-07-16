package health

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for required-field fail-closed
// behavior of the Handler (Property 11). It reuses the shared handler seams
// (withHandlerSeams) from handler_test.go and the shared corruption combinator
// (GenCorruptedRequiredEvent) from generators_test.go — neither is redefined
// here.

// TestProperty11RequiredFieldFailClosed verifies that corrupting any single
// required detail field of an otherwise-valid event is fail-closed: the
// invocation always fails (returns a non-nil error), emits exactly one failure
// telemetry log (record_type == "aws_health_processing_failure"), and never
// emits the best-effort metric. The failure stage depends on how the field was
// corrupted:
//
//   - CorruptRemove: the required (string) field is absent, which decodes to
//     the JSON zero value ("") without error at Stage B, so Stage C validation
//     catches it. The failure_stage is "validation" and
//     missing_or_invalid_fields is exactly the corrupted key.
//   - CorruptIncompatibleType: the required field is present with a JSON type
//     incompatible with its string schema, so json.Unmarshal into DetailRequired
//     errors at Stage B. The failure_stage is "detail_parse" (the field is never
//     silently omitted).
//
// Feature: aws-health-event-lambda, Property 11: Required-field defects always fail the invocation
//
// Validates: Requirements 4.13, 5.1, 5.2, 5.3, 8.2
func TestProperty11RequiredFieldFailClosed(t *testing.T) {
	seams, restore := withHandlerSeams()
	defer restore()

	rapid.Check(t, func(t *rapid.T) {
		ev := GenCorruptedRequiredEvent().Draw(t, "corruptedRequiredEvent")
		raw := ev.Raw()

		// Reset captured output and the metric-invocation counter so the
		// assertions measure exactly this invocation.
		seams.buf.Reset()
		*seams.metricCalls = 0

		// Fail-closed: the invocation must fail with a non-nil error (Req 5.4,
		// 8.2).
		err := Handler(context.Background(), raw)
		if err == nil {
			t.Fatalf("corruption=%s kind=%s: expected non-nil error, got nil; input=%q",
				ev.Corruption.Key, ev.Corruption.Kind, raw)
		}

		out := seams.buf.Bytes()

		// Exactly one physical telemetry line was written (one '\n', trailing).
		if len(out) == 0 {
			t.Fatalf("corruption=%s kind=%s: handler emitted no telemetry log; input=%q",
				ev.Corruption.Key, ev.Corruption.Kind, raw)
		}
		if n := bytes.Count(out, []byte{'\n'}); n != 1 {
			t.Fatalf("corruption=%s kind=%s: expected exactly one newline (one physical line), got %d; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, n, out)
		}
		if out[len(out)-1] != '\n' {
			t.Fatalf("corruption=%s kind=%s: output does not end with trailing newline; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, out)
		}

		// The metric must never be emitted on any failure path (Req 7.6, 8.5).
		if *seams.metricCalls != 0 {
			t.Fatalf("corruption=%s kind=%s: metric invoked %d times, want 0 on failure path",
				ev.Corruption.Key, ev.Corruption.Kind, *seams.metricCalls)
		}

		// The single line is a failure record (Req 8.1).
		var top map[string]json.RawMessage
		if err := json.Unmarshal(out, &top); err != nil {
			t.Fatalf("corruption=%s kind=%s: unmarshal telemetry line: %v; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, err, out)
		}
		var recordType string
		if err := json.Unmarshal(top["record_type"], &recordType); err != nil {
			t.Fatalf("corruption=%s kind=%s: unmarshal record_type: %v; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, err, out)
		}
		if recordType != "aws_health_processing_failure" {
			t.Fatalf("corruption=%s kind=%s: record_type = %q, want %q; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, recordType, "aws_health_processing_failure", out)
		}

		var failureStage string
		if err := json.Unmarshal(top["failure_stage"], &failureStage); err != nil {
			t.Fatalf("corruption=%s kind=%s: unmarshal failure_stage: %v; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, err, out)
		}

		switch ev.Corruption.Kind {
		case CorruptRemove:
			// An absent required (string) field decodes to "" at Stage B and is
			// caught by Stage C validation (Req 5.1, 5.2, 5.3).
			if failureStage != "validation" {
				t.Fatalf("corruption=%s kind=%s: failure_stage = %q, want %q; output=%q",
					ev.Corruption.Key, ev.Corruption.Kind, failureStage, "validation", out)
			}

			// missing_or_invalid_fields must be present and, for a single
			// corruption, contain exactly the corrupted key (Req 5.3).
			rawFields, ok := top["missing_or_invalid_fields"]
			if !ok {
				t.Fatalf("corruption=%s kind=%s: validation failure missing missing_or_invalid_fields; output=%q",
					ev.Corruption.Key, ev.Corruption.Kind, out)
			}
			var fields []string
			if err := json.Unmarshal(rawFields, &fields); err != nil {
				t.Fatalf("corruption=%s kind=%s: unmarshal missing_or_invalid_fields: %v; output=%q",
					ev.Corruption.Key, ev.Corruption.Kind, err, out)
			}
			if len(fields) != 1 || fields[0] != ev.Corruption.Key {
				t.Fatalf("corruption=%s kind=%s: missing_or_invalid_fields = %v, want exactly [%q]; output=%q",
					ev.Corruption.Key, ev.Corruption.Kind, fields, ev.Corruption.Key, out)
			}

		case CorruptIncompatibleType:
			// A required field with an incompatible JSON type errors during
			// Stage B decode and is never silently omitted (Req 4.13, 8.2).
			if failureStage != "detail_parse" {
				t.Fatalf("corruption=%s kind=%s: failure_stage = %q, want %q; output=%q",
					ev.Corruption.Key, ev.Corruption.Kind, failureStage, "detail_parse", out)
			}

		default:
			t.Fatalf("corruption=%s: unexpected corruption kind %v", ev.Corruption.Key, ev.Corruption.Kind)
		}
	})
}
