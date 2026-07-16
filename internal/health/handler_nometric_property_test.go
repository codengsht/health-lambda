package health

import (
	"context"
	"encoding/json"
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for the "no metric on any failure
// path" behavior of the Handler (Property 15). It reuses the shared handler
// seams (withHandlerSeams) and raw-input generator (genMalformedRaw) from
// handler_test.go and the corruption combinator (GenCorruptedRequiredEvent)
// from generators_test.go — none of which are redefined here. For the
// write/serialize failure sub-case it installs the always-failing errWriter
// (defined in writer_test.go, same package) so an otherwise-valid event still
// drives the handler down the write-failure path.

// nometricFailureCategory labels which failure family a drawn raw input is
// exercising so an assertion failure can report the origin.
type nometricFailureCategory string

const (
	// nmEnvelopeParse: purely malformed raw that fails envelope decoding.
	nmEnvelopeParse nometricFailureCategory = "envelope_parse"
	// nmDetailOrValidation: a valid event with one required detail field
	// corrupted, which fails either detail_parse (incompatible type) or
	// validation (removed/empty) — both are failure paths.
	nmDetailOrValidation nometricFailureCategory = "detail_or_validation"
)

// TestProperty15NoMetricOnFailure verifies that the best-effort
// Notification_Activity_Metric is never emitted on any failure path. For every
// envelope-parse, detail-parse, validation, and success-log write/serialize
// failure the handler returns a non-nil error and the mock metric helper is
// invoked zero times.
//
// Feature: aws-health-event-lambda, Property 15: No metric on any failure path
//
// Validates: Requirements 4.14, 5.5, 7.6, 8.5
func TestProperty15NoMetricOnFailure(t *testing.T) {
	// Section 1: envelope_parse, detail_parse, and validation failures. These
	// all run through the buffer-backed writer installed by withHandlerSeams,
	// so the write itself succeeds and the only failures come from the parse /
	// validate stages.
	t.Run("parse_and_validation_failures", func(t *testing.T) {
		seams, restore := withHandlerSeams()
		defer restore()

		rapid.Check(t, func(t *rapid.T) {
			cat := rapid.SampledFrom([]nometricFailureCategory{
				nmEnvelopeParse, nmDetailOrValidation,
			}).Draw(t, "failureCategory")

			var raw json.RawMessage
			switch cat {
			case nmEnvelopeParse:
				raw = genMalformedRaw().Draw(t, "malformed")
			case nmDetailOrValidation:
				raw = GenCorruptedRequiredEvent().Draw(t, "corruptedRequired").Raw()
			}

			// Reset the metric-invocation counter so it measures exactly this
			// invocation.
			*seams.metricCalls = 0
			seams.buf.Reset()

			err := Handler(context.Background(), raw)

			// Every failure path returns a non-nil error (Req 8.6) ...
			if err == nil {
				t.Fatalf("category=%s: expected non-nil error on failure path, got nil; input=%q",
					cat, raw)
			}
			// ... and never emits the best-effort metric (Req 4.14, 5.5, 7.6, 8.5).
			if *seams.metricCalls != 0 {
				t.Fatalf("category=%s: metric invoked %d times on failure path, want 0; input=%q",
					cat, *seams.metricCalls, raw)
			}
		})
	})

	// Section 2: success-log write/serialize failure. An otherwise-valid event
	// is fed through the always-failing errWriter so WriteLine returns an
	// error; the metric must still be suppressed. This sub-case saves and
	// restores the two package-level seams directly because it needs a failing
	// outputWriter rather than the buffer installed by withHandlerSeams.
	t.Run("write_failure", func(t *testing.T) {
		origWriter := outputWriter
		origMetric := emitMetric
		defer func() {
			outputWriter = origWriter
			emitMetric = origMetric
		}()

		metricCalls := 0
		outputWriter = errWriter{}
		emitMetric = func(_ DetailRequired, _ string) {
			metricCalls++
		}

		rapid.Check(t, func(t *rapid.T) {
			raw := GenValidEvent().Draw(t, "validEvent").Raw()

			metricCalls = 0

			err := Handler(context.Background(), raw)

			// The forced write failure must surface as a non-nil error (Req 4.14) ...
			if err == nil {
				t.Fatalf("expected non-nil error on write-failure path, got nil; input=%q", raw)
			}
			// ... and the metric must be suppressed (Req 7.6, 8.5).
			if metricCalls != 0 {
				t.Fatalf("metric invoked %d times on write-failure path, want 0; input=%q",
					metricCalls, raw)
			}
		})
	})
}
