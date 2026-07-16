package health

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"pgregory.net/rapid"
)

// This file is the shared handler test file for the health package. It is
// created first (by task 15.2) and defines reusable test seams and raw-input
// generators that the remaining handler property tests (tasks 15.3-15.8) can
// reuse. To avoid symbol collisions across those separately-authored test
// files, the shared helpers defined here use handler-specific names:
//
//   - handlerSeams / withHandlerSeams — install and restore the handler's two
//     injectable package-level seams (outputWriter, emitMetric) with a
//     buffer + counting no-op metric mock.
//   - rawInputCategory / handlerRawInput — label and carry a generated raw
//     payload plus the category it came from.
//   - genMalformedRaw — purely malformed raw inputs (invalid JSON, non-object
//     JSON, empty).
//   - genHandlerRawInput — a mixed generator drawing valid, corrupted-required,
//     corrupted-optional, and malformed raw inputs.
//
// Tasks 15.3-15.8 SHOULD reuse these helpers and MUST NOT redefine them.

// ---------------------------------------------------------------------------
// Shared handler test seams
// ---------------------------------------------------------------------------

// handlerSeams bundles the test doubles installed for a Handler invocation:
// the buffer capturing telemetry log output (outputWriter) and a pointer to the
// count of metric-emitter invocations (emitMetric).
type handlerSeams struct {
	// buf captures everything the handler writes via the outputWriter seam.
	buf *bytes.Buffer
	// metricCalls counts how many times the emitMetric seam was invoked.
	metricCalls *int
}

// withHandlerSeams installs test doubles for the handler's two injectable
// package-level seams — outputWriter (a fresh *bytes.Buffer) and emitMetric (a
// counting no-op mock) — and returns the installed seams plus a restore
// function. Callers MUST defer the restore function so the original seams are
// reinstated after the test (save/restore pattern).
func withHandlerSeams() (*handlerSeams, func()) {
	origWriter := outputWriter
	origMetric := emitMetric

	buf := &bytes.Buffer{}
	calls := 0

	outputWriter = buf
	emitMetric = func(_ DetailRequired, _ string) {
		calls++
	}

	restore := func() {
		outputWriter = origWriter
		emitMetric = origMetric
	}
	return &handlerSeams{buf: buf, metricCalls: &calls}, restore
}

// ---------------------------------------------------------------------------
// Shared raw-input generators
// ---------------------------------------------------------------------------

// rawInputCategory labels the origin of a generated raw handler input so
// failures can report which family of input triggered them.
type rawInputCategory string

const (
	catValid        rawInputCategory = "valid"
	catCorruptedReq rawInputCategory = "corrupted_required"
	catCorruptedOpt rawInputCategory = "corrupted_optional"
	catMalformed    rawInputCategory = "malformed"
)

// handlerRawInput carries a generated raw payload plus the category it was
// drawn from.
type handlerRawInput struct {
	category rawInputCategory
	raw      json.RawMessage
}

// genMalformedRaw generates purely malformed raw inputs that are not a valid
// EventBridge envelope object: empty/whitespace, syntactically invalid JSON,
// and well-formed but non-object JSON values (array, number, string, bool,
// null). Every one of these must drive the handler down the envelope_parse
// failure path.
func genMalformedRaw() *rapid.Generator[json.RawMessage] {
	return rapid.Custom(func(t *rapid.T) json.RawMessage {
		s := rapid.SampledFrom([]string{
			"",            // empty
			"   ",         // whitespace only
			"{",           // truncated object
			"}",           // stray brace
			"not json",    // not JSON at all
			`{"a":}`,      // invalid object
			`{"detail":}`, // invalid detail value
			`{"id":`,      // truncated
			"[]",          // non-object: empty array
			"[1,2,3]",     // non-object: array
			"123",         // non-object: number
			"3.14",        // non-object: number
			`"a string"`,  // non-object: string
			"true",        // non-object: bool
			"false",       // non-object: bool
			"null",        // non-object: null
		}).Draw(t, "malformed")
		return json.RawMessage(s)
	})
}

// genHandlerRawInput draws a raw handler input mixing all four categories:
// valid events, corrupted-required events, corrupted-optional events, and
// purely malformed raw inputs. Each category is equally likely per draw so a
// rapid.Check run exercises every failure and success path.
func genHandlerRawInput() *rapid.Generator[handlerRawInput] {
	return rapid.Custom(func(t *rapid.T) handlerRawInput {
		cat := rapid.SampledFrom([]rawInputCategory{
			catValid, catCorruptedReq, catCorruptedOpt, catMalformed,
		}).Draw(t, "category")

		var raw json.RawMessage
		switch cat {
		case catValid:
			raw = GenValidEvent().Draw(t, "validEvent").Raw()
		case catCorruptedReq:
			raw = GenCorruptedRequiredEvent().Draw(t, "corruptedRequired").Raw()
		case catCorruptedOpt:
			raw = GenCorruptedOptionalEvent().Draw(t, "corruptedOptional").Raw()
		case catMalformed:
			raw = genMalformedRaw().Draw(t, "malformed")
		}
		return handlerRawInput{category: cat, raw: raw}
	})
}

// ---------------------------------------------------------------------------
// Property 1: Exactly one telemetry log per invocation
// ---------------------------------------------------------------------------

// TestProperty1ExactlyOneTelemetryLog verifies that for any raw input payload
// (well-formed or malformed, valid or invalid) the handler emits exactly one
// physical telemetry log line — a success log on the valid path or a failure
// log on any failure path. "Exactly one physical line" means the captured
// output contains exactly one '\n' byte and ends with that trailing '\n' (no
// interior newline).
//
// Feature: aws-health-event-lambda, Property 1: Exactly one telemetry log per invocation
//
// Validates: Requirements 1.2, 4.1
func TestProperty1ExactlyOneTelemetryLog(t *testing.T) {
	seams, restore := withHandlerSeams()
	defer restore()

	rapid.Check(t, func(t *rapid.T) {
		in := genHandlerRawInput().Draw(t, "rawInput")

		// Reset the captured output before each invocation so the assertion
		// measures exactly this invocation's telemetry.
		seams.buf.Reset()

		// The handler's error result is intentionally not asserted here: this
		// property concerns only the number of physical telemetry lines, which
		// must be exactly one on both the success and failure paths.
		_ = Handler(context.Background(), in.raw)

		out := seams.buf.Bytes()

		// Exactly one telemetry line was written.
		if len(out) == 0 {
			t.Fatalf("category=%s: handler emitted no telemetry log for input %q", in.category, in.raw)
		}

		// Exactly one '\n' in the whole output (one physical line, no interior
		// newline).
		if n := bytes.Count(out, []byte{'\n'}); n != 1 {
			t.Fatalf("category=%s: expected exactly one newline (one physical line), got %d; output=%q input=%q",
				in.category, n, out, in.raw)
		}

		// The single '\n' must be the trailing terminator.
		if out[len(out)-1] != '\n' {
			t.Fatalf("category=%s: output does not end with the trailing newline; output=%q input=%q",
				in.category, out, in.raw)
		}
	})
}
