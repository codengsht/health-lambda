# Implementation Plan: AWS Health Event Lambda

## Overview

This plan implements a Go AWS Lambda that receives AWS Health events from EventBridge and emits telemetry through a strict decode → validate → emit pipeline. The approach is test-driven and bottom-up: the pure, deterministic components (timestamp parser, duration calculator, description selector, decoders, validator, record builders) are implemented and property/unit tested first, then wired together by the handler orchestrator, and finally the outward-facing seams (log writer, metric emitter, and `main` registration) are integrated with injectable seams so the whole pipeline is testable without a live Lambda or Datadog.

Language: Go, using `github.com/aws/aws-lambda-go` and `github.com/DataDog/datadog-lambda-go`. Property-based tests use `pgregory.net/rapid` with a minimum of 100 iterations per property. Each property-based test is tagged with a comment of the form:
`// Feature: aws-health-event-lambda, Property {number}: {property_text}`

Out of scope (context only, no tasks): the EventBridge rule and its filtering, the Lambda asynchronous on-failure destination / Lambda DLQ resources, the EventBridge target DLQ, async retry/tuning configuration, the Datadog dashboard, and Datadog authentication/transport internals (handled by the attached Datadog extension).

## Tasks

- [x] 1. Set up Go module, dependencies, and data models
  - [x] 1.1 Initialize the Go module and add dependencies
    - Run `go mod init` for the function module and create the source directory layout
    - Add `github.com/aws/aws-lambda-go`, `github.com/DataDog/datadog-lambda-go`, and the property-based testing library `pgregory.net/rapid`
    - Verify the toolchain builds with `go build ./...`
    - _Requirements: 1.5, 7.1_

  - [x] 1.2 Define all input and output data model structs
    - Define input models: `Envelope` (with `Detail json.RawMessage`), `DetailRequired` (9 required string fields), `DetailOptionalRaw` (optional fields as `json.RawMessage`), and `DetailOptional` (tolerantly-decoded result with pointer/`json.RawMessage` fields)
    - Define output models: `EventBridgeMeta`, `AWSHealth` (required fields plus `omitempty` optionals, `DurationSeconds *int64`, `DurationCalculationStatus string`), `SuccessRecord` (`record_type`, `message`, `eventbridge`, `aws_health`), and `FailureRecord` (`record_type`, `failure_stage`, `message`, optional `eventbridge`, optional `missing_or_invalid_fields`)
    - Use JSON tags exactly as specified in the design so Health fields nest under `aws_health` and envelope fields under `eventbridge` (no Datadog-reserved top-level keys)
    - Define the `DurationResult` struct (`Seconds *int64`, `Status string`) and the `ValidationResult` struct (`MissingOrInvalidFields []string`)
    - _Requirements: 4.2, 4.3, 4.4, 4.5, 4.6, 4.7, 4.8, 4.9, 4.10, 4.11, 6.1, 8.1, 8.2, 8.4_

  - [x]* 1.3 Create shared property-test generators and helpers
    - Implement a valid-event generator (envelopes + details with all required fields populated and randomized optional fields: present/absent/null/incompatible-type)
    - Implement a status generator (`closed`, `open`, `upcoming`, arbitrary non-empty strings, empty) and a timestamp generator (conforming and non-conforming strings, plus ordered/unordered start/end pairs)
    - Implement a corruption combinator that mutates exactly one field of a valid event to an incompatible type or removes it
    - These helpers back the fail-open (Property 7) and fail-closed (Property 11) tests and the duration/status tests
    - _Requirements: 1.2_

- [x] 2. Implement timestamp parser
  - [x] 2.1 Implement `ParseHealthTime`
    - Define `const HealthEventTimeFormat = "Mon, 2 Jan 2006 15:04:05 MST"`
    - Implement `ParseHealthTime(s string) (time.Time, bool)` wrapping `time.Parse`; return `(t, true)` on success and `(zero, false)` on failure, never panicking
    - _Requirements: 5.2, 6.1_

  - [x]* 2.2 Write property test for the timestamp parser
    - **Property 19: Timestamp parser round-trips AWS format** — for any time formatted with `Health_Event_Time_Format`, `ParseHealthTime` returns success and a time equal to whole-second precision; for any non-conforming string it returns failure without panicking
    - **Validates: Requirements 5.2, 6.1**

  - [x]* 2.3 Write unit tests for the timestamp parser
    - Cover concrete AWS-format examples, empty string, and malformed strings
    - _Requirements: 5.2_

- [x] 3. Implement duration calculator
  - [x] 3.1 Implement `ComputeDuration`
    - Implement `ComputeDuration(statusCode, startTime, endTime string) DurationResult` using `ParseHealthTime`, following the design decision table
    - Set `Seconds` only when `statusCode == "closed"` with both timestamps parseable and `endTime >= startTime`, computed as `int64(end.Sub(start).Seconds())`; set `Status` to `calculated`, `missing_end_time`, `invalid_end_time`, `negative_duration`, `not_final`, or `unsupported_status` per the table
    - _Requirements: 6.1, 6.2, 6.3, 6.4, 6.5, 6.6_

  - [x]* 3.2 Write property test for duration presence
    - **Property 12: Duration presence invariant** — `duration_seconds` is present iff `statusCode == "closed"` and both timestamps are present, parseable, and `endTime >= startTime`; when present it equals `endTime - startTime` in whole seconds
    - **Validates: Requirements 6.1**

  - [x]* 3.3 Write property test for duration status classification
    - **Property 13: Duration status classification** — `duration_calculation_status` is exactly `calculated`, `missing_end_time`, `invalid_end_time`, `negative_duration`, `not_final`, or `unsupported_status` per the corresponding conditions; a result is always produced (no event discarded on status)
    - **Validates: Requirements 6.2, 6.3, 6.4, 6.5, 6.6**

  - [x]* 3.4 Write unit tests for duration boundary cases
    - Cover `endTime == startTime` yielding `duration_seconds == 0` with status `calculated`
    - _Requirements: 6.1_

- [x] 4. Implement description selector
  - [x] 4.1 Implement `SelectLatestDescription`
    - Implement `SelectLatestDescription(rawEventDescription json.RawMessage) (string, bool)` interpreting the value as an array of `{language, latestDescription}`
    - Select the first entry with `language == "en_US"` and non-empty `latestDescription`; otherwise the first entry with any non-empty `latestDescription`; return `("", false)` when none exists or the field is absent/malformed
    - _Requirements: 4.8_

  - [x]* 4.2 Write property test for description selection
    - **Property 9: Description selection rule** — `latest_description` equals the `latestDescription` of the first `en_US` non-empty entry if one exists, otherwise the first non-empty entry, and is omitted when none exists
    - **Validates: Requirements 4.8**

  - [x]* 4.3 Write unit tests for description selector edge cases
    - Cover no `en_US` entry, empty `eventDescription` array, and non-array input (dropped)
    - _Requirements: 4.8_

- [x] 5. Checkpoint - Ensure all tests pass
  - Ensure all pure-component tests pass, ask the user if questions arise.

- [x] 6. Implement envelope decoder (Stage A)
  - [x] 6.1 Implement `DecodeEnvelope`
    - Implement `DecodeEnvelope(raw json.RawMessage) (Envelope, error)` capturing `id`, `source`, `detail-type`, `account`, `region`, `time`, and the raw `detail`
    - Return an error only when the top-level JSON is not parseable as an envelope object; defer absent/invalid `detail` to Stage B so envelope diagnostics remain available
    - _Requirements: 1.6, 8.1, 2.1, 3.3_

  - [x]* 6.2 Write unit tests for the envelope decoder
    - Cover valid envelopes, invalid/non-object JSON (error), and envelopes with missing/null `detail` (no error at Stage A)
    - _Requirements: 8.1_

- [x] 7. Implement detail decoder (Stage B)
  - [x] 7.1 Implement required-field detail decoding (fail-closed)
    - Implement `DecodeDetail(rawDetail json.RawMessage) (DetailRequired, DetailOptional, error)` beginning with the required-field path: confirm `detail` is present and a JSON object, otherwise return a `detail_parse` error
    - Decode required fields into `DetailRequired`; a required field present with an incompatible JSON type yields a `detail_parse` error (never silently omitted)
    - _Requirements: 8.2, 4.13, 5.1_

  - [x] 7.2 Implement tolerant optional-field decoding (fail-open)
    - Decode `DetailOptionalRaw` and individually decode each optional field into `DetailOptional`, dropping any field that is absent, null, or schema-incompatible without failing the event
    - Accept only JSON strings for `endTime`, `lastUpdatedTime`, `backupEvent`, `page`, `totalPages` (preserve strings, no boolean/numeric coercion); accept `affectedAccount` only as a string matching the 12-digit AWS account format; run the description selector for `eventDescription`; preserve `affectedEntities` raw only when it is an array
    - _Requirements: 4.6, 4.7, 4.9, 4.10, 4.12, 2.3, 2.4, 2.5, 2.7, 5.6, 8.3_

  - [x]* 7.3 Write unit tests for tolerant optional decoding
    - Cover `affectedAccount` as number/bool/object (dropped), format-mismatch account (dropped), `lastUpdatedTime` non-string (dropped), and required-field wrong-type producing a `detail_parse` error
    - _Requirements: 4.7, 2.5, 2.7, 8.3, 4.13_

- [x] 8. Implement required-field validator (Stage C)
  - [x] 8.1 Implement `Validate`
    - Implement `Validate(d DetailRequired, eventRegion string) ValidationResult` checking the 9 required fields for presence and non-empty value and that `startTime` parses under `Health_Event_Time_Format`
    - Return the complete list of every failed field (not first-only); never inspect optional fields
    - _Requirements: 5.1, 5.2, 5.3, 3.5_

  - [x]* 8.2 Write unit tests for the validator
    - Cover each required field missing/empty individually, multiple simultaneous failures (full list), and unparseable `startTime`
    - _Requirements: 5.1, 5.2, 5.3_

- [x] 9. Checkpoint - Ensure all tests pass
  - Ensure all decode/validate tests pass, ask the user if questions arise.

- [x] 10. Implement success log record builder
  - [x] 10.1 Implement `BuildSuccessRecord`
    - Implement `BuildSuccessRecord(env Envelope, req DetailRequired, opt DetailOptional, dur DurationResult) SuccessRecord`
    - Set `record_type = aws_health_public_issue`, a non-empty human-readable `message`, populate `eventbridge` (`receiving_account` from envelope `account`, `delivery_region` from envelope `region`) and `aws_health` (all 9 required fields plus present optionals via `omitempty`), and copy the duration seconds/status; never use delivery region as impacted region
    - _Requirements: 4.2, 4.3, 4.4, 4.5, 4.6, 4.7, 4.8, 4.9, 4.10, 4.11, 2.2, 2.6, 3.1, 3.2, 3.3, 3.4, 6.1_

  - [x]* 10.2 Write property test for success record shape and fidelity
    - **Property 4: Success record shape and required-field fidelity** — `record_type == "aws_health_public_issue"`, non-empty `message`, an `eventbridge` object, and an `aws_health` object with all nine required fields equal to the input
    - **Validates: Requirements 3.2, 4.2, 4.4**

  - [x]* 10.3 Write property test for no Datadog-reserved top-level attributes
    - **Property 5: No Datadog-reserved top-level attributes** — serialized JSON has no top-level `service`, `status`, or `timestamp`; Health attributes nest under `aws_health` and envelope metadata under `eventbridge`
    - **Validates: Requirements 4.3**

  - [x]* 10.4 Write property test for field provenance
    - **Property 6: Field provenance is exact** — `eventbridge.receiving_account` only from envelope `account`, `aws_health.event_region` only from `detail.eventRegion`, `eventbridge.delivery_region` only from envelope `region`; when they differ `event_region` never takes the envelope `region`
    - **Validates: Requirements 2.1, 3.1, 3.3, 3.4**

  - [x]* 10.5 Write property test for optional string preservation
    - **Property 8: Optional string fields preserved without coercion** — `backup_event`, `page`, and `total_pages` equal the input strings exactly, with no boolean/numeric coercion
    - **Validates: Requirements 4.10**

  - [x]* 10.6 Write property test for affected/receiving account handling
    - **Property 10: Affected/Receiving account handling** — `receiving_account` included and distinct from `affected_account` when envelope `account` is non-empty, omitted when empty/absent; `affected_account` included only for a non-empty account-format string, omitted otherwise; invocation still succeeds in all cases
    - **Validates: Requirements 2.2, 2.3, 2.4, 2.6, 4.11**

- [x] 11. Implement failure log record builder
  - [x] 11.1 Implement `BuildFailureRecord`
    - Implement `BuildFailureRecord(stage string, msg string, env *Envelope, missingOrInvalid []string) FailureRecord`
    - Set `record_type = aws_health_processing_failure` and `failure_stage` ∈ {`envelope_parse`, `detail_parse`, `validation`}; include `eventbridge` diagnostics only when `env != nil`; include `missing_or_invalid_fields` only for `validation`; never include the raw payload
    - _Requirements: 8.1, 8.2, 8.4, 5.3_

  - [x]* 11.2 Write property test for failure diagnostics
    - **Property 18: Failure logs carry diagnostics, never the raw payload** — post-envelope failures (`detail_parse`, `validation`) include available `eventbridge` diagnostics; no failure log (including `envelope_parse`) ever contains the complete raw payload
    - **Validates: Requirements 8.4**

  - [x]* 11.3 Write unit tests for the failure record builder
    - Cover `envelope_parse` omitting `eventbridge`, `detail_parse`/`validation` including diagnostics, and `missing_or_invalid_fields` present only for `validation`
    - _Requirements: 8.4_

- [x] 12. Implement log writer with injectable seam
  - [x] 12.1 Implement `WriteLine`
    - Implement `WriteLine(w io.Writer, record any) error` that marshals the record with `encoding/json` (CR/LF inside strings auto-escaped) and writes exactly one physical line plus a single trailing `\n`
    - Return an error if marshal or write fails (drives the Req 4.14 error path); accept an injectable `io.Writer` for testing
    - _Requirements: 4.1, 4.14_

  - [x]* 12.2 Write property test for single-physical-line output
    - **Property 2: Output is always a single physical line** — for any record (success or failure), including string fields with embedded CR/LF, the output is a single physical line with all CR/LF JSON-escaped and exactly one trailing terminator
    - **Validates: Requirements 4.1**

  - [x]* 12.3 Write unit tests for the log writer
    - Cover a normal record and a forced-failure `io.Writer` returning an error
    - _Requirements: 4.1, 4.14_

- [x] 13. Implement metric emitter with injectable seam
  - [x] 13.1 Implement `EmitMetric`
    - Implement `EmitMetric(req DetailRequired, eventRegion string)` calling the Datadog distribution metric helper `aws.health.issue.received` exactly once with sample value `1`
    - Attach only bounded-cardinality tags `aws_service`, `event_type_category`, `event_scope_code`, `health_status` (from `statusCode`), `event_region`; exclude `eventArn`, `communicationId`, envelope `id`, and any unbounded identifier
    - Route the metric call through an injectable function seam (default: `ddlambda.Metric`) so tests can substitute a mock; recover and ignore any panic so metric emission never affects the handler result
    - _Requirements: 7.1, 7.2, 7.3, 7.5_

  - [x]* 13.2 Write property test for metric emission and bounded tags
    - **Property 14: Metric emitted exactly once on success with bounded tags** — using a mock emitter, `Metric("aws.health.issue.received", 1, tags...)` is invoked exactly once with value `1`, tag keys are exactly `{aws_service, event_type_category, event_scope_code, health_status, event_region}`, and no tag value equals `eventArn`, `communicationId`, or envelope `id`
    - **Validates: Requirements 7.1, 7.2, 7.3**

- [x] 14. Checkpoint - Ensure all tests pass
  - Ensure all builder, writer, and metric tests pass, ask the user if questions arise.

- [x] 15. Implement handler orchestrator and wire components together
  - [x] 15.1 Implement `Handler`
    - Implement `Handler(ctx context.Context, raw json.RawMessage) error` driving Stage A → B → C → build success record → write → metric, with injectable seams for the `io.Writer` and metric emitter
    - On each failure stage, build and write exactly one failure log with the matching `failure_stage` and return a non-nil error; emit the metric only after a successful write; suppress the metric on any failure (parse, validation, or write/serialize)
    - _Requirements: 1.2, 1.5, 1.6, 8.1, 8.2, 8.5, 8.6, 5.4, 5.5, 4.14, 7.6_

  - [x]* 15.2 Write property test for exactly one telemetry log
    - **Property 1: Exactly one telemetry log per invocation** — for any raw input (well-formed or malformed, valid or invalid), the handler emits exactly one physical telemetry log line
    - **Validates: Requirements 1.2, 4.1**

  - [x]* 15.3 Write property test for no filtering / no dedup
    - **Property 3: Every parseable, valid event produces a success log** — for any valid event regardless of service/region/type or repeated `eventArn`/`communicationId`, processing it N times produces N success logs
    - **Validates: Requirements 1.3, 1.4**

  - [x]* 15.4 Write property test for optional fail-open
    - **Property 7: Optional fields are fail-open** — corrupting any single optional field to absent/null/incompatible type omits that field from the success log while the invocation still succeeds (nil error) and emits a success log
    - **Validates: Requirements 2.5, 2.7, 4.6, 4.7, 4.9, 4.12, 5.6, 8.3**

  - [x]* 15.5 Write property test for required-field fail-closed
    - **Property 11: Required-field defects always fail the invocation** — an absent/empty/unparseable-`startTime` required field returns a non-nil error and a `validation` failure log listing exactly the failed fields; a required field with an incompatible JSON type returns a non-nil error and a `detail_parse` failure log (never silently omitted)
    - **Validates: Requirements 4.13, 5.1, 5.2, 5.3, 8.2**

  - [x]* 15.6 Write property test for no metric on any failure path
    - **Property 15: No metric on any failure path** — for any envelope parse, detail parse, validation, or write/serialize failure, the mock metric helper is never invoked
    - **Validates: Requirements 4.14, 5.5, 7.6, 8.5**

  - [x]* 15.7 Write property test for failure error and matching stage
    - **Property 16: Every failure returns a non-nil error with the matching failure stage** — for any failing input the handler returns a non-nil error and emits exactly one failure log with `record_type == "aws_health_processing_failure"` and the `failure_stage` matching the failure point
    - **Validates: Requirements 5.4, 8.1, 8.6**

  - [x]* 15.8 Write property test for serialization/write-failure isolation
    - **Property 17: Serialization/write failure returns error and suppresses metric** — using a forced-failure writer on a valid event, the handler returns a non-nil error and does not invoke the metric helper
    - **Validates: Requirements 4.14**

- [x] 16. Wire Lambda entrypoint and structural verification
  - [x] 16.1 Implement `main` and register the handler
    - Implement `main` calling `lambda.Start(Handler)` with the `func(ctx context.Context, raw json.RawMessage) error` signature so envelope deserialization happens inside the handler
    - Ensure no DLQ/SQS client is imported or invoked anywhere in the handler path (failure is signaled only by the returned error)
    - _Requirements: 1.5, 8.6, 8.7_

  - [x]* 16.2 Write structural / smoke tests
    - Assert the handler is registered with a `json.RawMessage` parameter (signature assertion), the metric is submitted as a Datadog distribution sample (emitter call configuration), and no DLQ/SQS client is imported in the handler path (dependency/inspection assertion)
    - _Requirements: 1.5, 7.4, 8.7_

- [x] 17. Final checkpoint - Ensure all tests pass
  - Ensure the full build and all property, unit, and structural tests pass, ask the user if questions arise.

## Notes

- Tasks marked with `*` are optional test tasks and can be skipped for a faster MVP, though they carry the correctness guarantees for this feature.
- Each property-based test runs a minimum of 100 iterations and is tagged with `// Feature: aws-health-event-lambda, Property {number}: {property_text}`.
- All 19 correctness properties are covered: P1 (15.2), P2 (12.2), P3 (15.3), P4 (10.2), P5 (10.3), P6 (10.4), P7 (15.4), P8 (10.5), P9 (4.2), P10 (10.6), P11 (15.5), P12 (3.2), P13 (3.3), P14 (13.2), P15 (15.6), P16 (15.7), P17 (15.8), P18 (11.2), P19 (2.2).
- Structural requirements (1.5, 7.4, 8.7) are verified by smoke/inspection tests rather than property tests, per the design's Testing Strategy.
- Pure components are implemented and tested before the handler wires them together; the outward-facing writer and metric emitter use injectable seams so the pipeline is fully testable without a live Lambda or Datadog.
- Checkpoints ensure incremental validation at natural boundaries.

## Task Dependency Graph

```json
{
  "waves": [
    { "id": 0, "tasks": ["1.1"] },
    { "id": 1, "tasks": ["1.2"] },
    { "id": 2, "tasks": ["1.3", "2.1", "4.1", "6.1"] },
    { "id": 3, "tasks": ["2.2", "3.1", "4.2", "6.2", "7.1", "8.1"] },
    { "id": 4, "tasks": ["2.3", "3.2", "4.3", "7.2", "8.2", "10.1", "11.1", "12.1", "13.1"] },
    { "id": 5, "tasks": ["3.3", "7.3", "10.2", "11.2", "12.2", "13.2", "15.1"] },
    { "id": 6, "tasks": ["3.4", "10.3", "11.3", "12.3", "15.2", "16.1"] },
    { "id": 7, "tasks": ["10.4", "15.3", "16.2"] },
    { "id": 8, "tasks": ["10.5", "15.4"] },
    { "id": 9, "tasks": ["10.6", "15.5"] },
    { "id": 10, "tasks": ["15.6"] },
    { "id": 11, "tasks": ["15.7"] },
    { "id": 12, "tasks": ["15.8"] }
  ]
}
```
