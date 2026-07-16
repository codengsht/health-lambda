package health

import (
	"context"
	"encoding/json"
	"testing"

	"pgregory.net/rapid"
)

// This file implements Property 16 (task 15.7): every failing input drives the
// handler down a failure path that returns a non-nil error and emits exactly
// one failure log whose failure_stage matches the point at which processing
// failed.
//
// It reuses the shared handler seams and generators defined in handler_test.go
// (withHandlerSeams, genMalformedRaw, GenCorruptedRequiredEvent) and MUST NOT
// redefine them.

// failingInput carries a raw payload that must fail processing together with
// the failure_stage the handler is expected to report for it.
type failingInput struct {
	raw           json.RawMessage
	expectedStage string
}

// genFailingInput draws a failing raw payload paired with its expected
// failure_stage. It covers the three failure points of the pipeline:
//
//   - malformed raw (genMalformedRaw)                 -> "envelope_parse"
//   - corrupted-required, incompatible-type corruption -> "detail_parse"
//   - corrupted-required, field removed                -> "validation"
//
// For the corrupted-required case the corruption kind determines the expected
// stage: an incompatible JSON type fails at Stage B (detail_parse) while a
// removed required field decodes but fails Stage C (validation).
func genFailingInput() *rapid.Generator[failingInput] {
	return rapid.Custom(func(t *rapid.T) failingInput {
		which := rapid.SampledFrom([]string{"malformed", "corruptedRequired"}).Draw(t, "failKind")

		switch which {
		case "malformed":
			return failingInput{
				raw:           genMalformedRaw().Draw(t, "malformed"),
				expectedStage: FailureStageEnvelopeParse,
			}
		default: // corruptedRequired
			ce := GenCorruptedRequiredEvent().Draw(t, "corruptedRequired")
			expected := FailureStageValidation
			if ce.Corruption.Kind == CorruptIncompatibleType {
				expected = FailureStageDetailParse
			}
			return failingInput{
				raw:           ce.Raw(),
				expectedStage: expected,
			}
		}
	})
}

// TestProperty16FailureErrorAndStage verifies that for any failing input the
// handler returns a non-nil error and emits exactly one failure telemetry log
// with record_type == "aws_health_processing_failure" and a failure_stage that
// matches the point at which processing failed.
//
// Feature: aws-health-event-lambda, Property 16: Every failure returns a non-nil error with the matching failure stage
//
// Validates: Requirements 5.4, 8.1, 8.6
func TestProperty16FailureErrorAndStage(t *testing.T) {
	seams, restore := withHandlerSeams()
	defer restore()

	rapid.Check(t, func(t *rapid.T) {
		in := genFailingInput().Draw(t, "failingInput")

		// Reset the captured output so the assertions measure exactly this
		// invocation's telemetry.
		seams.buf.Reset()

		err := Handler(context.Background(), in.raw)

		// Every failing input must return a non-nil error (Req 5.4, 8.6).
		if err == nil {
			t.Fatalf("expected non-nil error for failing input (expectedStage=%s), got nil; input=%q",
				in.expectedStage, in.raw)
		}

		out := seams.buf.Bytes()
		if len(out) == 0 {
			t.Fatalf("expected exactly one failure log (expectedStage=%s), got none; input=%q",
				in.expectedStage, in.raw)
		}

		// Exactly one physical telemetry line.
		if n := bytesCountNewline(out); n != 1 {
			t.Fatalf("expected exactly one telemetry line (expectedStage=%s), got %d newlines; output=%q input=%q",
				in.expectedStage, n, out, in.raw)
		}

		var rec FailureRecord
		if err := json.Unmarshal(out, &rec); err != nil {
			t.Fatalf("failure log is not valid JSON (expectedStage=%s): %v; output=%q input=%q",
				in.expectedStage, err, out, in.raw)
		}

		// record_type identifies this as a processing-failure log (Req 8.1).
		if rec.RecordType != recordTypeFailure {
			t.Fatalf("expected record_type=%q, got %q; input=%q",
				recordTypeFailure, rec.RecordType, in.raw)
		}

		// failure_stage matches the point at which processing failed (Req 8.6).
		if rec.FailureStage != in.expectedStage {
			t.Fatalf("expected failure_stage=%q, got %q; output=%q input=%q",
				in.expectedStage, rec.FailureStage, out, in.raw)
		}
	})
}

// bytesCountNewline counts '\n' bytes in b. It is a tiny local helper so this
// file does not depend on any additional import beyond the standard ones.
func bytesCountNewline(b []byte) int {
	n := 0
	for _, c := range b {
		if c == '\n' {
			n++
		}
	}
	return n
}
