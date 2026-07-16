package health

// This file implements the failure log record builder (design section "9.
// Failure Log Record Builder"). It assembles the FailureRecord emitted on any
// failure path (Req 8.1, 8.2, 5.3) and never includes the raw event payload
// (Req 8.4).

// recordTypeFailure is the top-level record_type for a processing-failure
// Structured_Log (Req 8.1, 8.2).
const recordTypeFailure = "aws_health_processing_failure"

// Failure stage values for FailureRecord.FailureStage. These identify the point
// in the decode -> validate pipeline at which processing failed and are exported
// for reuse by the handler (Req 8.1, 8.2, 5.3).
const (
	// FailureStageEnvelopeParse indicates the raw payload could not be
	// deserialized into an Envelope (Stage A, Req 8.1). No envelope diagnostics
	// are available, so the eventbridge object is omitted.
	FailureStageEnvelopeParse = "envelope_parse"
	// FailureStageDetailParse indicates the detail was absent/null/not an object
	// or a required field had an incompatible JSON type (Stage B, Req 8.2).
	FailureStageDetailParse = "detail_parse"
	// FailureStageValidation indicates one or more required fields were missing,
	// empty, or invalid (Stage C, Req 5.3).
	FailureStageValidation = "validation"
)

// BuildFailureRecord assembles the failure Structured_Log for a failed
// invocation (design section "9. Failure Log Record Builder").
//
// It sets record_type to aws_health_processing_failure and failure_stage to the
// supplied stage, which is one of envelope_parse, detail_parse, or validation
// (Req 8.1, 8.2, 5.3). msg is carried through verbatim as the human-readable
// message.
//
// EventBridge diagnostics are included only when the envelope has already been
// parsed (env != nil); for envelope_parse failures env is nil and the
// eventbridge object is omitted via omitempty (Req 8.4). When present, the
// diagnostics are sourced exactly as on the success record: receiving_account
// from the envelope account, delivery_region from the envelope region, plus id,
// source, detail_type, and notification_time.
//
// missing_or_invalid_fields is included only for validation failures, and only
// when at least one field is reported; for other stages or an empty slice it is
// omitted (Req 5.3).
//
// The failure record never carries the complete raw event payload (Req 8.4).
func BuildFailureRecord(stage string, msg string, env *Envelope, missingOrInvalid []string) FailureRecord {
	rec := FailureRecord{
		RecordType:   recordTypeFailure,
		FailureStage: stage,
		Message:      msg,
	}

	// Include envelope diagnostics only when the envelope was parsed (Req 8.4).
	if env != nil {
		rec.EventBridge = &EventBridgeMeta{
			ID:               env.ID,
			Source:           env.Source,
			DetailType:       env.DetailType,
			ReceivingAccount: env.Account, // Req 2.1 (omitempty)
			DeliveryRegion:   env.Region,  // Req 3.3, 3.4 (never event_region)
			NotificationTime: env.Time,
		}
	}

	// Include missing_or_invalid_fields only for validation failures with at
	// least one reported field (Req 5.3).
	if stage == FailureStageValidation && len(missingOrInvalid) > 0 {
		rec.MissingOrInvalidFields = missingOrInvalid
	}

	return rec
}
