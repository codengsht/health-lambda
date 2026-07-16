package health

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// This file implements the handler orchestrator (design section "1. Handler
// (orchestrator)"). The handler drives the strict decode -> validate -> emit
// pipeline (Stage A -> B -> C -> build success record -> write -> metric) and
// owns the single decision of what failure_stage applies and when to return a
// non-nil error (Req 1.2, 8.6).
//
// Two outward-facing seams are injected as package-level variables so the whole
// pipeline is testable without a live Lambda or Datadog:
//
//   - outputWriter is the io.Writer the telemetry log is written to. It
//     defaults to os.Stdout in production; tests substitute a buffer or a
//     forced-failure writer.
//   - emitMetric is the function used to emit the best-effort
//     Notification_Activity_Metric. It defaults to EmitMetric; tests substitute
//     a mock to observe (or count) invocations.
//
// The handler MUST route all output and metric emission through these seams and
// never call os.Stdout or EmitMetric directly.
var (
	// outputWriter is the injectable stdout seam for telemetry logs (Req 4.1).
	outputWriter io.Writer = os.Stdout
	// emitMetric is the injectable metric-emitter seam (Req 7.1, 7.6).
	emitMetric = EmitMetric
)

// Handler is the Lambda handler registered via lambda.Start(Handler). It
// receives the raw EventBridge payload as json.RawMessage so that envelope
// deserialization happens inside the handler and an envelope parse failure is
// observable and loggable (Req 1.5, 1.6).
//
// It processes exactly one Health_Event_Detail per invocation (Req 1.2) and
// guarantees exactly one telemetry log per invocation: a success log on the
// valid path, or exactly one failure log with the matching failure_stage on any
// failure path. Every failure path writes its failure log and returns a non-nil
// error so the Lambda service routes the invocation to its asynchronous failure
// destination (Req 8.6).
//
// The best-effort Notification_Activity_Metric is emitted only after the success
// log is written successfully; it is suppressed on every failure path, including
// envelope parse, detail parse, validation, and success-log serialize/write
// failures (Req 7.6, 8.5, 4.14).
func Handler(_ context.Context, raw json.RawMessage) error {
	// Stage A: decode the EventBridge envelope. On failure no envelope
	// diagnostics are available, so the failure log omits the eventbridge
	// object (env == nil) (Req 1.6, 8.1).
	env, err := DecodeEnvelope(raw)
	if err != nil {
		msg := fmt.Sprintf("failed to parse EventBridge envelope: %v", err)
		rec := BuildFailureRecord(FailureStageEnvelopeParse, msg, nil, nil)
		_ = WriteLine(outputWriter, rec)
		return fmt.Errorf("envelope parse failure: %w", err)
	}

	// Stage B: decode the Health_Event_Detail. A detail that is absent, null,
	// not an object, or has a required field with an incompatible JSON type is a
	// detail_parse failure; the envelope diagnostics remain available (Req 8.2,
	// 4.13).
	req, opt, err := DecodeDetail(env.Detail)
	if err != nil {
		msg := fmt.Sprintf("failed to parse Health event detail: %v", err)
		rec := BuildFailureRecord(FailureStageDetailParse, msg, &env, nil)
		_ = WriteLine(outputWriter, rec)
		return fmt.Errorf("detail parse failure: %w", err)
	}

	// Stage C: validate the 9 required fields (Req 5). Any missing/empty/invalid
	// required field yields a validation failure log listing every failed field
	// and a non-nil error (Req 5.3, 5.4).
	result := Validate(req, req.EventRegion)
	if len(result.MissingOrInvalidFields) > 0 {
		msg := "one or more required Health event fields are missing, empty, or invalid"
		rec := BuildFailureRecord(FailureStageValidation, msg, &env, result.MissingOrInvalidFields)
		_ = WriteLine(outputWriter, rec)
		return fmt.Errorf("validation failure: %v", result.MissingOrInvalidFields)
	}

	// Compute duration status. DetailOptional.EndTime is *string and may be nil;
	// pass "" when absent so the calculator classifies it as missing_end_time
	// where applicable (Req 6).
	endTime := ""
	if opt.EndTime != nil {
		endTime = *opt.EndTime
	}
	dur := ComputeDuration(req.StatusCode, req.StartTime, endTime)

	// Emit stage: build and write the success log as a single physical line. A
	// serialization/write failure returns a non-nil error and suppresses the
	// metric (Req 4.14, 7.6).
	rec := BuildSuccessRecord(env, req, opt, dur)
	if err := WriteLine(outputWriter, rec); err != nil {
		return fmt.Errorf("write success log failure: %w", err)
	}

	// Metric stage: emit exactly one best-effort metric only after a successful
	// write (Req 7.1). Metric transport never affects the handler result
	// (Req 7.5); the handler returns nil on the fully successful path.
	emitMetric(req, req.EventRegion)
	return nil
}
