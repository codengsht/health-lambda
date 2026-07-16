# Design Document

## Overview

This document describes the design of a Go (Golang) AWS Lambda function that receives AWS Health events from Amazon EventBridge and emits observability telemetry. The function is intentionally minimal in responsibility: for every invocation it produces exactly one telemetry log line to stdout (the authoritative source of truth) and, on the success path only, one best-effort Datadog custom metric sample.

The design centers on a strict **decode → validate → emit** pipeline that runs inside the handler. The handler is registered with a raw JSON payload parameter (`json.RawMessage`) so that deserialization of the EventBridge envelope happens *inside* the handler and any envelope parse failure is observable and loggable (Req 1.5, 1.6). Decoding is deliberately two-staged and tolerant: required detail fields are decoded into a typed struct and fully validated (fail-closed), while optional fields are held as `json.RawMessage` and decoded individually so that a single schema-incompatible optional field is dropped rather thaexcen failing the whole event (fail-open).

Key design commitments, all traceable to the requirements:

- The Lambda performs **no filtering, no state persistence, and no deduplication** — all filtering is done by the EventBridge rule before invocation (Req 1.2, 1.3, 1.4).
- The **structured log is the source of truth**; the metric is best-effort and never affects the handler result (Req 7.5).
- **Failure is signaled only by returning a non-nil error** so the Lambda service routes the invocation to its asynchronous failure destination. The Lambda never writes to or manages any DLQ (Req 8.6, 8.7).
- Health detail fields are nested under an `aws_health` object to avoid colliding with Datadog-reserved top-level attributes (`service`, `status`, `timestamp`) (Req 4.3).

### Scope Boundary (context only)

This design covers **only the Lambda code**. The following are explicitly out of scope and are mentioned here only for context: the EventBridge rule and its filtering, the Lambda asynchronous on-failure destination / Lambda DLQ resources, the EventBridge target DLQ, asynchronous retry/tuning configuration, the downstream Datadog dashboard, and Datadog authentication/transport internals (handled by the already-attached Datadog Lambda extension).

## Architecture

### High-Level Component Flow

The handler orchestrates a fixed pipeline of pure(ish) components. Every component below the handler is deterministic and unit/property testable in isolation; only the handler, the stdout writer, and the metric emitter touch the outside world.

```mermaid
flowchart TD
    A[Lambda service invokes handler with raw json.RawMessage] --> B[Stage A: Envelope Decoder]
    B -->|parse fails| F1[Build failure log: failure_stage=envelope_parse]
    F1 --> E1[Write failure log to stdout]
    E1 --> R1[Return non-nil error]

    B -->|ok| C[Stage B: Detail Decoder]
    C -->|required field missing/wrong type or detail absent| F2[Build failure log: failure_stage=detail_parse]
    F2 --> E2[Write failure log w/ envelope diagnostics]
    E2 --> R2[Return non-nil error]

    C -->|ok, optional fields decoded tolerantly| D[Stage C: Required-Field Validator]
    D -->|missing/empty/invalid required field| F3[Build failure log: failure_stage=validation + missing_or_invalid_fields]
    F3 --> E3[Write failure log w/ envelope diagnostics]
    E3 --> R3[Return non-nil error]

    D -->|valid| G[Duration Calculator]
    G --> H[Success Log Record Builder]
    H --> I{Serialize + write success log to stdout}
    I -->|write/serialize fails| R4[Return non-nil error, NO metric]
    I -->|ok| J[Metric Emitter: ddlambda.Metric x1, best-effort]
    J --> K[Return nil error]
```

### Pipeline Stages

The processing pipeline has three decode/validate stages (A, B, C) followed by two emit stages. This staging is what makes each distinct failure mode independently observable via `failure_stage`.

- **Stage A — Envelope Parse (Req 1.6, 8.1):** Deserialize the top-level EventBridge envelope from the raw payload. On failure, the only diagnostics available are none from the envelope; emit a failure log with `failure_stage=envelope_parse` and return an error.
- **Stage B — Detail Parse (Req 8.2, 4.13):** Confirm `detail` is present and a JSON object, then decode its **required** fields into a typed struct. A schema-incompatible required field (or absent/null/non-object `detail`) is a `detail_parse` failure. Optional fields are decoded individually and tolerantly; a schema-incompatible optional field is dropped and never causes a `detail_parse` failure (Req 8.2, 8.3, 4.12).
- **Stage C — Required-Field Validation (Req 5):** Validate the 9 required fields are present, correctly typed, and non-empty, and that `startTime` parses under `Health_Event_Time_Format`. On failure, emit a `validation` failure log listing every failed field and return an error.
- **Emit (success):** Compute duration status, build the success record, serialize to a single line, write to stdout. A serialization/write failure returns an error and suppresses the metric (Req 4.14).
- **Metric (success only):** After a successful write, emit exactly one best-effort Datadog metric (Req 7.1).

### Design Rationale: Why Two-Stage Tolerant Decoding

A naive single `json.Unmarshal` into a fully-typed detail struct would fail the entire event if *any* optional field (e.g. `affectedAccount` arriving as a number, or a malformed `affectedEntities`) had an unexpected type. The requirements demand the opposite behavior for optional fields (fail-open, Req 4.12, 5.6) while still failing closed on required fields (Req 4.13, 8.2). Holding optional fields as `json.RawMessage` and decoding each in isolation cleanly separates these two policies: a required-field type error aborts to `detail_parse`, an optional-field type error is silently dropped.

### Handler Registration Rationale (Req 1.5, 1.6)

The handler is registered as `lambda.Start(handler)` where `handler` has signature `func(ctx context.Context, raw json.RawMessage) error`. Using `json.RawMessage` rather than a pre-deserialized `events.CloudWatchEvent` means the aws-lambda-go runtime does **not** unmarshal the envelope before the handler runs. If the runtime deserialized the envelope, an envelope parse failure would surface as an opaque runtime error before any of our logging code executed, making `envelope_parse` failures unobservable. Deserializing inside the handler keeps that failure mode in our control.

## Components and Interfaces

All components live in a single Go module. Below, each component is described with its Go-style interface and the requirements it satisfies. Signatures are illustrative of the contract, not final code.

### 1. Handler (orchestrator)

```go
// Registered via lambda.Start(Handler). Raw payload per Req 1.5.
func Handler(ctx context.Context, raw json.RawMessage) error
```

Responsibilities:
- Drive Stage A → B → C → emit → metric.
- Own the single decision of what `failure_stage` applies and when to return a non-nil error (Req 8.6).
- Guarantee exactly one telemetry log per invocation (success or failure).
- Guarantee the metric is emitted only on the fully successful path (Req 7.6, 8.5).

### 2. Envelope Decoder (Stage A)

```go
func DecodeEnvelope(raw json.RawMessage) (Envelope, error)
```

- Unmarshals the top-level EventBridge envelope, capturing `id`, `source`, `detail-type`, `account`, `region`, `time`, and the raw `detail` (`json.RawMessage`, not yet decoded).
- Returns an error only when the top-level JSON is not parseable as an envelope object (Req 8.1). Absent/invalid `detail` is deferred to Stage B so envelope diagnostics remain available for the failure log.

### 3. Detail Decoder (Stage B)

```go
func DecodeDetail(rawDetail json.RawMessage) (DetailRequired, DetailOptional, error)
```

- First confirms `detail` is present and a JSON object; otherwise returns a `detail_parse` error (Req 8.2).
- Decodes the required fields into `DetailRequired`. A required field present with an incompatible JSON type yields a `detail_parse` error (Req 4.13, 8.2).
- Decodes optional fields tolerantly into `DetailOptional`, each held as `json.RawMessage` and individually decoded; on a per-field type mismatch the field is dropped and decoding continues (Req 4.12, 5.6, 8.3).

Note: The distinction between "required field present but wrong type" (Stage B `detail_parse`) and "required field absent/empty" (Stage C `validation`) is intentional. A wrong JSON *type* on a required field is a schema/parse problem; an absent or empty value is a content/validation problem.

### 4. Required-Field Validator (Stage C)

```go
type ValidationResult struct {
    MissingOrInvalidFields []string
}
func Validate(d DetailRequired, eventRegion string) ValidationResult
```

- Checks the 9 required fields for presence + non-empty value: `eventArn`, `communicationId`, `service`, `eventTypeCode`, `eventTypeCategory`, `eventScopeCode`, `statusCode`, `startTime`, `eventRegion` (Req 5.1, 3.5).
- Verifies `startTime` parses under `Health_Event_Time_Format` (Req 5.2); an unparseable `startTime` is reported in `missing_or_invalid_fields`.
- Returns the complete list of every failed field (not just the first) so the failure log is actionable (Req 5.3).
- Never inspects optional fields (Req 5.6).

### 5. Timestamp Parser

```go
const HealthEventTimeFormat = "Mon, 2 Jan 2006 15:04:05 MST"
func ParseHealthTime(s string) (time.Time, bool)
```

- Single unit-testable helper wrapping `time.Parse(HealthEventTimeFormat, s)` (Req, Health_Event_Time_Format).
- Returns `(t, true)` on success, `(zero, false)` on failure — never panics.
- Used by both the validator (for `startTime`) and the duration calculator (for `startTime`/`endTime`).

### 6. Duration Calculator

```go
type DurationResult struct {
    Seconds *int64 // present only when Status == calculated
    Status  string // one of the fixed status values below
}
func ComputeDuration(statusCode, startTime, endTime string) DurationResult
```

Produces `aws_health.duration_seconds` (optional) and always sets `aws_health.duration_calculation_status` (Req 6). Decision table:

| statusCode | endTime state | duration_seconds | duration_calculation_status |
|---|---|---|---|
| `closed` | present, parseable, `endTime >= startTime` | `endTime - startTime` (whole seconds) | `calculated` |
| `closed` | missing / null | omitted | `missing_end_time` |
| `closed` | present, not parseable | omitted | `invalid_end_time` |
| `closed` | present, parseable, `endTime < startTime` | omitted | `negative_duration` |
| `open` or `upcoming` | any | omitted | `not_final` |
| any other non-empty value | any | omitted | `unsupported_status` |

`unsupported_status` ensures a future AWS status value never causes the event to be discarded (Req 6.6). Duration is computed as whole seconds via `int64(end.Sub(start).Seconds())` (truncation to whole seconds; Req 6.1).

### 7. Description Selector

```go
func SelectLatestDescription(rawEventDescription json.RawMessage) (string, bool)
```

- Interprets `eventDescription` as an array of `{language, latestDescription}` (Req 4.8).
- Selection order: first entry with `language == "en_US"` and non-empty `latestDescription`; otherwise the first entry with any non-empty `latestDescription`.
- Returns `("", false)` when no suitable entry exists or the field is absent/malformed (optional, tolerant). Captures only the latest update text, not cumulative history.

### 8. Success Log Record Builder

```go
func BuildSuccessRecord(env Envelope, req DetailRequired, opt DetailOptional, dur DurationResult) SuccessRecord
```

- Assembles the nested `SuccessRecord` (see Data Models) with `record_type = aws_health_public_issue`, a human-readable `message`, the `eventbridge` object, and the `aws_health` object (Req 4.2, 4.4, 4.5).
- Omits any optional field that is absent/null/invalid (Req 4.12) by relying on pointer fields + `omitempty`.
- Sources fields precisely: `receiving_account` from envelope `account` (Req 2.1), `event_region` from `detail.eventRegion` (Req 3.1), `delivery_region` from envelope `region` (Req 3.3), never using delivery region as impacted region (Req 3.4).

### 9. Failure Log Record Builder

```go
func BuildFailureRecord(stage string, msg string, env *Envelope, missingOrInvalid []string) FailureRecord
```

- Builds `FailureRecord` with `record_type = aws_health_processing_failure` and `failure_stage` ∈ {`envelope_parse`, `detail_parse`, `validation`} (Req 8.1, 8.2, 5.3).
- Includes available envelope diagnostics under `eventbridge` when the envelope was parsed (`env != nil`) (Req 8.4). For `envelope_parse` failures `env` is nil and the `eventbridge` object is omitted.
- Includes `missing_or_invalid_fields` only for `validation` failures.
- **Never** includes the complete raw payload (Req 8.4).

### 10. Log Writer

```go
func WriteLine(w io.Writer, record any) error
```

- Marshals the record with `encoding/json` and writes exactly one physical line to stdout.
- Because `encoding/json` escapes control characters (including CR `\r` and LF `\n`) inside string values, embedded CR/LF are JSON-escaped automatically, guaranteeing a single physical line (Req 4.1). Exactly one trailing `\n` is written after the JSON object.
- Returns an error if marshal or write fails; this drives the Req 4.14 error path.

### 11. Metric Emitter

```go
func EmitMetric(req DetailRequired, eventRegion string)
```

- Calls `ddlambda.Metric("aws.health.issue.received", 1, tags...)` exactly once (Req 7.1).
- Tags (bounded cardinality only, Req 7.2): `aws_service`, `event_type_category`, `event_scope_code`, `health_status`, `event_region`. `health_status` is sourced from `statusCode`.
- Excludes `eventArn`, `communicationId`, envelope `id`, and any unbounded identifier (Req 7.3).
- Returns nothing; `ddlambda.Metric` reports no transport status, so this is best-effort and never affects the handler result (Req 7.5). Called only after a successful log write, never on any failure path (Req 7.6, 8.5).

## Data Models

All models are Go structs. Input models use pointers / `json.RawMessage` where tolerant decoding is required; output models use pointers + `omitempty` so absent optional fields are omitted from the emitted JSON.

### Input: EventBridge Envelope

```go
type Envelope struct {
    ID         string          `json:"id"`
    Source     string          `json:"source"`
    DetailType string          `json:"detail-type"`
    Account    string          `json:"account"`      // -> Receiving_Account (Req 2.1)
    Region     string          `json:"region"`       // -> Delivery_Region only (Req 3.3, 3.4)
    Time       string          `json:"time"`         // -> notification_time
    Detail     json.RawMessage `json:"detail"`       // decoded in Stage B
}
```

### Input: Detail Required Fields (fail-closed)

```go
type DetailRequired struct {
    EventArn          string `json:"eventArn"`
    CommunicationID   string `json:"communicationId"`
    Service           string `json:"service"`
    EventTypeCode     string `json:"eventTypeCode"`
    EventTypeCategory string `json:"eventTypeCategory"`
    EventScopeCode    string `json:"eventScopeCode"`
    StatusCode        string `json:"statusCode"`
    StartTime         string `json:"startTime"`
    EventRegion       string `json:"eventRegion"`
}
```

A required field arriving with a non-string JSON type causes `json.Unmarshal` into this struct to error, which Stage B maps to a `detail_parse` failure (Req 4.13, 8.2). Absent/empty string values pass Stage B but are caught by Stage C validation (Req 5).

### Input: Detail Optional Fields (fail-open, tolerant)

To decode optional fields without letting a bad one fail the event, they are captured as raw messages and decoded individually.

```go
type DetailOptionalRaw struct {
    EndTime          json.RawMessage `json:"endTime"`
    LastUpdatedTime  json.RawMessage `json:"lastUpdatedTime"`
    AffectedAccount  json.RawMessage `json:"affectedAccount"`
    EventDescription json.RawMessage `json:"eventDescription"`
    AffectedEntities json.RawMessage `json:"affectedEntities"`
    BackupEvent      json.RawMessage `json:"backupEvent"`
    Page             json.RawMessage `json:"page"`
    TotalPages       json.RawMessage `json:"totalPages"`
}

// Result of tolerant per-field decoding; each field only set when valid.
type DetailOptional struct {
    EndTime          *string          // string only (Req 4.6)
    LastUpdatedTime  *string          // string only; non-string dropped (Req 4.7)
    AffectedAccount  *string          // string matching AWS account format only (Req 2.3, 2.5, 2.7)
    LatestDescription *string         // selected en_US/first non-empty (Req 4.8)
    AffectedEntities json.RawMessage  // array preserved as-is (Req 4.9)
    BackupEvent      *string          // string preserved, no coercion (Req 4.10)
    Page             *string          // decimal string preserved (Req 4.10)
    TotalPages       *string          // decimal string preserved (Req 4.10)
}
```

Tolerant decode rules per field:
- `endTime`, `lastUpdatedTime`, `backupEvent`, `page`, `totalPages`: accept only JSON string; any other type / null / absent → dropped (Req 4.6, 4.7, 4.10).
- `affectedAccount`: accept only JSON string matching the AWS account identifier format (12-digit); non-string, empty, or format-mismatch → dropped (Req 2.4, 2.5, 2.7).
- `eventDescription`: array → run Description Selector; anything else → drop (Req 4.8).
- `affectedEntities`: array → preserve raw; anything else → drop (Req 4.9).

`backupEvent`, `page`, `totalPages` deliberately preserve the AWS string representation (`"true"`/`"false"`, decimal strings) without boolean/numeric coercion (Req 4.10).

### Output: Success Structured Log

```go
type EventBridgeMeta struct {
    ID               string  `json:"id,omitempty"`
    Source           string  `json:"source,omitempty"`
    DetailType       string  `json:"detail_type,omitempty"`
    ReceivingAccount string  `json:"receiving_account,omitempty"` // Req 2.2, 2.6
    DeliveryRegion   string  `json:"delivery_region,omitempty"`   // Req 3.3
    NotificationTime string  `json:"notification_time,omitempty"`
}

type AWSHealth struct {
    // Required (always present on success) - Req 4.4
    EventArn          string `json:"event_arn"`
    CommunicationID   string `json:"communication_id"`
    Service           string `json:"service"`
    EventTypeCode     string `json:"event_type_code"`
    EventTypeCategory string `json:"event_type_category"`
    EventScopeCode    string `json:"event_scope_code"`
    StatusCode        string `json:"status_code"`
    StartTime         string `json:"start_time"`
    EventRegion       string `json:"event_region"`
    // Optional (omitempty) - Req 4.6-4.11
    EndTime           *string          `json:"end_time,omitempty"`
    LastUpdatedTime   *string          `json:"last_updated_time,omitempty"`
    LatestDescription *string          `json:"latest_description,omitempty"`
    AffectedEntities  json.RawMessage  `json:"affected_entities,omitempty"`
    AffectedAccount   *string          `json:"affected_account,omitempty"`
    BackupEvent       *string          `json:"backup_event,omitempty"`
    Page              *string          `json:"page,omitempty"`
    TotalPages        *string          `json:"total_pages,omitempty"`
    // Duration - Req 6
    DurationSeconds          *int64 `json:"duration_seconds,omitempty"`
    DurationCalculationStatus string `json:"duration_calculation_status"`
}

type SuccessRecord struct {
    RecordType string          `json:"record_type"` // "aws_health_public_issue"
    Message    string          `json:"message"`
    EventBridge EventBridgeMeta `json:"eventbridge"`
    AWSHealth  AWSHealth       `json:"aws_health"`
}
```

Health fields are nested under `aws_health` (and envelope fields under `eventbridge`) so no Datadog-reserved top-level attribute (`service`, `status`, `timestamp`) is used (Req 4.3).

### Output: Failure Structured Log

```go
type FailureRecord struct {
    RecordType            string           `json:"record_type"`   // "aws_health_processing_failure"
    FailureStage          string           `json:"failure_stage"` // envelope_parse | detail_parse | validation
    Message               string           `json:"message"`
    EventBridge           *EventBridgeMeta `json:"eventbridge,omitempty"`             // omitted for envelope_parse (Req 8.4)
    MissingOrInvalidFields []string        `json:"missing_or_invalid_fields,omitempty"` // validation only (Req 5.3)
}
```

The failure record never carries the raw payload (Req 8.4). `eventbridge` diagnostics are populated whenever the envelope was successfully parsed (detail_parse and validation stages).

## Correctness Properties

*A property is a characteristic or behavior that should hold true across all valid executions of a system — essentially, a formal statement about what the system should do. Properties serve as the bridge between human-readable specifications and machine-verifiable correctness guarantees.*

The following properties were derived from the acceptance-criteria prework and consolidated to remove redundancy. Each is universally quantified and intended to be implemented as a single property-based test (minimum 100 iterations). Structural/architectural criteria (handler registration 1.5, distribution semantics 7.4, no-DLQ 8.7) are verified by inspection/smoke tests rather than PBT and are noted in the Testing Strategy.

### Property 1: Exactly one telemetry log per invocation

*For any* raw input payload (well-formed or malformed, valid or invalid), the handler emits exactly one physical telemetry log line — a success log on the valid path or a failure log on any failure path.

**Validates: Requirements 1.2, 4.1**

### Property 2: Output is always a single physical line

*For any* record produced by the handler (success or failure), including detail string fields containing embedded carriage-return or newline characters, the serialized stdout output is a single physical line (no unescaped interior newline) with all CR/LF JSON-escaped and exactly one trailing line terminator.

**Validates: Requirements 4.1**

### Property 3: Every parseable, valid event produces a success log (no filtering, no dedup)

*For any* valid event — regardless of its service, region, event type, or whether its `eventArn`/`communicationId` was seen before — processing it N times produces N success logs; no valid event is discarded, filtered, or deduplicated.

**Validates: Requirements 1.3, 1.4**

### Property 4: Success record shape and required-field fidelity

*For any* valid event, the success record has `record_type == "aws_health_public_issue"`, a non-empty `message`, an `eventbridge` object, and an `aws_health` object containing all nine required fields (`event_arn`, `communication_id`, `service`, `event_type_code`, `event_type_category`, `event_scope_code`, `status_code`, `start_time`, `event_region`) with values equal to the corresponding input fields.

**Validates: Requirements 3.2, 4.2, 4.4**

### Property 5: No Datadog-reserved top-level attributes

*For any* success record, the serialized JSON has no top-level key named `service`, `status`, or `timestamp`; all Health detail attributes appear nested under `aws_health` and all envelope metadata under `eventbridge`.

**Validates: Requirements 4.3**

### Property 6: Field provenance is exact

*For any* event, `eventbridge.receiving_account` is sourced only from the envelope `account`, `aws_health.event_region` only from `detail.eventRegion`, and `eventbridge.delivery_region` only from the envelope `region`; when envelope `region` and `detail.eventRegion` differ, `event_region` never takes the envelope `region` value.

**Validates: Requirements 2.1, 3.1, 3.3, 3.4**

### Property 7: Optional fields are fail-open

*For any* event that is otherwise valid, corrupting any single optional field (`endTime`, `lastUpdatedTime`, `affectedAccount`, `eventDescription`, `affectedEntities`, `backupEvent`, `page`, `totalPages`) to absent, null, or a schema-incompatible JSON type causes that field to be omitted from the success log while the invocation still succeeds (returns nil error) and emits a success log.

**Validates: Requirements 2.5, 2.7, 4.6, 4.7, 4.9, 4.12, 5.6, 8.3**

### Property 8: Optional string fields preserved without coercion

*For any* event with `backupEvent`, `page`, or `totalPages` present as a JSON string, the emitted `aws_health.backup_event`, `aws_health.page`, and `aws_health.total_pages` equal the input strings exactly, with no boolean or numeric coercion.

**Validates: Requirements 4.10**

### Property 9: Description selection rule

*For any* `eventDescription` array, `aws_health.latest_description` equals the `latestDescription` of the first entry with `language == "en_US"` and non-empty `latestDescription` if one exists, otherwise the `latestDescription` of the first entry with any non-empty value, and is omitted when no such entry exists.

**Validates: Requirements 4.8**

### Property 10: Affected/Receiving account handling

*For any* event, `receiving_account` is included and distinct from `affected_account` when envelope `account` is non-empty and omitted when it is empty/absent; `affected_account` is included only when `detail.affectedAccount` is a non-empty string matching the AWS account identifier format, and omitted otherwise — in all cases the invocation still succeeds.

**Validates: Requirements 2.2, 2.3, 2.4, 2.6, 4.11**

### Property 11: Required-field defects always fail the invocation

*For any* event where a required field is absent, empty, or (for `startTime`) unparseable under `Health_Event_Time_Format`, the handler returns a non-nil error and emits a `validation` failure log whose `missing_or_invalid_fields` array lists exactly the set of failed required fields; where a required field is present with an incompatible JSON type, the handler returns a non-nil error and emits a `detail_parse` failure log (the field is never silently omitted).

**Validates: Requirements 4.13, 5.1, 5.2, 5.3, 8.2**

### Property 12: Duration presence invariant

*For any* event, `aws_health.duration_seconds` is present if and only if `statusCode == "closed"` and both `startTime` and `endTime` are present, parseable under `Health_Event_Time_Format`, and `endTime >= startTime`; when present it equals `endTime - startTime` expressed as whole seconds.

**Validates: Requirements 6.1**

### Property 13: Duration status classification

*For any* event, `aws_health.duration_calculation_status` is exactly: `calculated` (closed with valid ordered timestamps), `missing_end_time` (closed, endTime absent/null), `invalid_end_time` (closed, endTime present but unparseable), `negative_duration` (closed, parseable, endTime < startTime), `not_final` (open/upcoming), or `unsupported_status` (any other non-empty status); in every case a success log is still emitted (no event discarded on status).

**Validates: Requirements 6.2, 6.3, 6.4, 6.5, 6.6**

### Property 14: Metric emitted exactly once on success with bounded tags

*For any* valid event whose success log is written successfully, `ddlambda.Metric("aws.health.issue.received", 1, tags...)` is invoked exactly once with sample value `1`, and the tag key set is exactly `{aws_service, event_type_category, event_scope_code, health_status, event_region}` with no tag value equal to `eventArn`, `communicationId`, or the envelope `id`.

**Validates: Requirements 7.1, 7.2, 7.3**

### Property 15: No metric on any failure path

*For any* input that results in an envelope parse failure, detail parse failure, validation failure, or success-log serialization/write failure, the metric helper is never invoked.

**Validates: Requirements 4.14, 5.5, 7.6, 8.5**

### Property 16: Every failure returns a non-nil error with the matching failure stage

*For any* failing input, the handler returns a non-nil error and emits exactly one failure log with `record_type == "aws_health_processing_failure"` and the `failure_stage` matching the point of failure (`envelope_parse`, `detail_parse`, or `validation`).

**Validates: Requirements 5.4, 8.1, 8.6**

### Property 17: Serialization/write failure returns error and suppresses metric

*For any* valid event, if serialization or writing the success log to stdout fails, the handler returns a non-nil error and does not invoke the metric helper.

**Validates: Requirements 4.14**

### Property 18: Failure logs carry diagnostics, never the raw payload

*For any* failure that occurs after the envelope has been parsed (`detail_parse`, `validation`), the failure log includes available `eventbridge` diagnostics (`id`, `source`, `detail_type`, `receiving_account`, `delivery_region`, `notification_time`); no failure log (including `envelope_parse`) ever contains the complete raw event payload.

**Validates: Requirements 8.4**

### Property 19: Timestamp parser round-trips AWS format

*For any* time value formatted with `Health_Event_Time_Format`, `ParseHealthTime` returns success and a time equal (to whole-second precision) to the original; for any string not conforming to the format, it returns failure without panicking.

**Validates: Requirements 5.2, 6.1**

## Error Handling

Error handling is organized around the three failure stages plus two isolation guarantees. In every failure case the handler emits exactly one failure log and returns a non-nil error; it never partially emits, never emits a metric, and never includes the raw payload.

### Stage A — Envelope Parse Failure (Req 8.1)

- Trigger: the raw payload cannot be deserialized into the `Envelope` (invalid JSON, or JSON that is not an object).
- Action: build a `FailureRecord` with `failure_stage = envelope_parse` and a human-readable `message`; the `eventbridge` object is omitted because no envelope diagnostics are available (`env == nil`).
- Result: write the failure log, return a non-nil error, do not emit a metric.

### Stage B — Detail Parse Failure (Req 8.2, 4.13)

- Trigger: `detail` is absent, null, not a JSON object, or a **required** field is present with an incompatible JSON type.
- Action: build a `FailureRecord` with `failure_stage = detail_parse`; include `eventbridge` diagnostics (envelope was parsed in Stage A).
- Not a trigger: a schema-incompatible **optional** field — decoded tolerantly and dropped, never causing a detail_parse failure (Req 8.3).
- Result: write the failure log, return a non-nil error, do not emit a metric.

### Stage C — Validation Failure (Req 5.3, 5.4)

- Trigger: any of the nine required fields is absent/empty, or `startTime` does not parse under `Health_Event_Time_Format`.
- Action: build a `FailureRecord` with `failure_stage = validation`, include `eventbridge` diagnostics, and populate `missing_or_invalid_fields` with every failed field (complete list, not first-only).
- Result: write the failure log, return a non-nil error, do not emit a metric.

### Serialization / Write Failure (Req 4.14)

- Trigger: marshaling the success record or writing it to stdout fails.
- Action: return a non-nil error and suppress the metric. (A best-effort attempt to emit a minimal failure log may be made, but the primary contract is the returned error.)
- Rationale: the metric must never represent an invocation whose authoritative log was not durably written.

### Metric-Failure Isolation (Req 7.5)

- `ddlambda.Metric` returns no transport status. The metric emitter is invoked only after a successful write and its outcome never changes the handler result. The handler does not synchronously verify Datadog delivery. To ensure a defect in metric emission cannot corrupt a successful invocation, the metric call is the last action and any panic within it is recovered and ignored (the log is already the source of truth).

### Error Signaling Model (Req 8.6, 8.7)

- Failure is signaled **only** by returning a non-nil error from the handler. The Lambda service's asynchronous retry then routes the exhausted invocation to the Lambda asynchronous failure destination / Lambda DLQ.
- The Lambda never writes to, creates, or manages any DLQ, and does not rely on the EventBridge target DLQ (which only captures pre-invocation delivery failures) to capture handler errors.

## Testing Strategy

The feature is well suited to property-based testing: the core logic (envelope/detail decoding, required-field validation, tolerant optional decoding, duration calculation, description selection, timestamp parsing, and log-record building) consists of pure functions with clear input/output behavior and universal properties. Property-based tests carry the bulk of correctness coverage; unit tests cover concrete examples and integration points; smoke tests cover structural/architectural requirements.

### Property-Based Tests

- Library: `pgregory.net/rapid` (or `testing/quick`) for Go. Property-based testing is not implemented from scratch.
- Each of Properties 1–19 is implemented by a **single** property-based test running a **minimum of 100 iterations**.
- Each test is tagged with a comment referencing its design property, using the format:
  `// Feature: aws-health-event-lambda, Property {number}: {property_text}`
- Generators:
  - A **valid-event generator** producing envelopes + details with all required fields populated and randomized optional fields (present/absent/null and, for tolerance tests, deliberately incompatible types).
  - A **status generator** covering `closed`, `open`, `upcoming`, arbitrary non-empty strings, and empty.
  - A **timestamp generator** producing both `Health_Event_Time_Format`-conforming and non-conforming strings, plus ordered/unordered start/end pairs.
  - A **corruption combinator** that, given a valid event, mutates exactly one field to an incompatible type or removes it — used by fail-open (Property 7) and fail-closed (Property 11) tests.
  - An **injectable writer** (`io.Writer` that can be forced to fail) and a **mock metric emitter** (records call count, value, and tags) to drive Properties 14, 15, 17.

### Unit Tests (examples, edge cases, integration points)

- Concrete AWS sample payloads (including account-specific issue events that omit `lastUpdatedTime`) decode and validate correctly.
- Edge cases: `affectedAccount` as number/bool/object (dropped), `lastUpdatedTime` non-string (dropped), `eventDescription` with no `en_US` entry, empty `eventDescription` array, `backupEvent = "true"`/`"false"` preserved as strings.
- Duration boundary: `endTime == startTime` yields `duration_seconds == 0` with status `calculated`.
- Failure-log content: `detail_parse` and `validation` logs include `eventbridge` diagnostics; `envelope_parse` omits them; no failure log contains the raw payload.

### Smoke / Structural Tests (not PBT)

- Handler is registered with a `json.RawMessage` parameter (Req 1.5) — verified by compilation and a signature assertion.
- The metric is submitted as a Datadog distribution sample (Req 7.4) — verified by the metric-emitter call configuration.
- No DLQ/SQS client is imported or invoked in the handler path (Req 8.7) — verified by inspection/dependency assertion.

### Coverage Mapping

Requirements verified by properties: 1.2, 1.3, 1.4, 2.1–2.7, 3.1–3.5, 4.1–4.14, 5.1–5.6, 6.1–6.6, 7.1, 7.2, 7.3, 7.5, 7.6, 8.1–8.6. Requirements verified by smoke/structural tests: 1.5, 7.4, 8.7. Requirement 1.6 is verified via the envelope_parse property (Property 16) which is only observable because deserialization happens inside the handler.
