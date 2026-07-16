package health

import (
	"context"
	"errors"
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for Property 17 of the feature
// design: the serialization/write-failure isolation guarantee. It verifies that
// when writing the success log to stdout fails, the handler returns a non-nil
// error and does NOT invoke the best-effort Notification_Activity_Metric helper
// (Req 4.14).
//
// The shared withHandlerSeams() helper installs a bytes.Buffer as outputWriter,
// which always succeeds and is therefore unsuitable for exercising the
// write-failure path. Instead this test saves and restores the outputWriter and
// emitMetric seams directly, installs a forced-failure writer, and installs a
// counting metric mock.

// failWriterP17 is an io.Writer whose Write always fails. It is used to force
// the success-log write-failure error path of the handler. A uniquely-named
// type is used (rather than reusing errWriter from writer_test.go) to avoid any
// duplicate-declaration risk across separately-authored test files.
type failWriterP17 struct{}

var errForcedWriteP17 = errors.New("forced write failure (P17)")

func (failWriterP17) Write(p []byte) (int, error) {
	return 0, errForcedWriteP17
}

// TestProperty17WriteFailureSuppressesMetric verifies that for any valid event,
// when the success-log write fails, the handler returns a non-nil error and the
// metric helper is never invoked.
//
// Feature: aws-health-event-lambda, Property 17: Serialization/write failure returns error and suppresses metric
//
// Validates: Requirements 4.14
func TestProperty17WriteFailureSuppressesMetric(t *testing.T) {
	// Save and restore the injectable handler seams around the whole check. A
	// bytes.Buffer (as installed by withHandlerSeams) always succeeds, so it is
	// intentionally NOT used here; a forced-failure writer is installed instead.
	origWriter := outputWriter
	origMetric := emitMetric
	defer func() {
		outputWriter = origWriter
		emitMetric = origMetric
	}()

	rapid.Check(t, func(t *rapid.T) {
		raw := GenValidEvent().Draw(t, "validEvent").Raw()

		// Force the success-log write to fail and count metric invocations.
		outputWriter = failWriterP17{}
		metricCalls := 0
		emitMetric = func(_ DetailRequired, _ string) {
			metricCalls++
		}

		err := Handler(context.Background(), raw)

		// The write failure must propagate as a non-nil error (Req 4.14).
		if err == nil {
			t.Fatalf("expected non-nil error on success-log write failure, got nil; input=%q", raw)
		}

		// The metric helper must not have been invoked (Req 4.14).
		if metricCalls != 0 {
			t.Fatalf("expected metric helper NOT to be invoked on write failure, got %d call(s); input=%q",
				metricCalls, raw)
		}
	})
}
