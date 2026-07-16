package health

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for the failure log record builder
// (BuildFailureRecord). It exercises Property 18 of the feature design: failure
// logs carry available envelope diagnostics after the envelope has been parsed,
// and no failure log ever contains the complete raw event payload.

// rawPayloadMarker is a distinctive substring embedded inside the generated
// envelope's raw detail payload. Because BuildFailureRecord copies only the
// bounded diagnostic fields (id/source/detail_type/account/region/time) and
// never the raw payload, this marker must never appear in the serialized
// failure record (Req 8.4).
const rawPayloadMarker = "RAW_PAYLOAD_MARKER_ac91f2e7_DO_NOT_LEAK"

// allowedFailureTopLevelKeys is the exact set of top-level JSON keys a
// FailureRecord may serialize. Notably it contains no "raw", "payload", or
// "detail" key, so the complete raw event payload can never be carried
// (Req 8.4).
var allowedFailureTopLevelKeys = map[string]bool{
	"record_type":               true,
	"failure_stage":             true,
	"message":                   true,
	"eventbridge":               true,
	"missing_or_invalid_fields": true,
}

// genDiagnosticEnvelope generates an Envelope with populated, non-empty
// diagnostic fields and a raw detail payload that embeds rawPayloadMarker. The
// marker lets the test prove the raw payload is never leaked into the failure
// record.
func genDiagnosticEnvelope() *rapid.Generator[Envelope] {
	return rapid.Custom(func(t *rapid.T) Envelope {
		id := GenNonEmptyString().Draw(t, "id")
		account := GenAWSAccountID().Draw(t, "account")
		region := GenNonEmptyString().Draw(t, "region")
		notifyTime := GenConformingTimestamp().Draw(t, "time")
		source := GenNonEmptyString().Draw(t, "source")
		detailType := GenNonEmptyString().Draw(t, "detailType")

		// Build a raw detail payload that carries the marker so we can assert it
		// never surfaces in the failure record.
		detail := map[string]any{
			"eventArn":    GenNonEmptyString().Draw(t, "eventArn"),
			"leakedField": rawPayloadMarker,
		}
		rawDetail, err := json.Marshal(detail)
		if err != nil {
			panic(fmt.Sprintf("failure_diagnostics: marshal detail: %v", err))
		}

		return Envelope{
			ID:         id,
			Source:     source,
			DetailType: detailType,
			Account:    account,
			Region:     region,
			Time:       notifyTime,
			Detail:     rawDetail,
		}
	})
}

// TestProperty18FailureDiagnosticsNeverRawPayload verifies that a post-envelope
// failure record (detail_parse, validation) carries the available eventbridge
// diagnostics sourced exactly from the parsed envelope, that an envelope_parse
// failure omits the eventbridge object entirely (no envelope available), and
// that in every case the serialized failure record neither exposes the complete
// raw payload nor uses a raw/payload/detail top-level key.
//
// Feature: aws-health-event-lambda, Property 18: Failure logs carry diagnostics, never the raw payload
//
// Validates: Requirements 8.4
func TestProperty18FailureDiagnosticsNeverRawPayload(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		env := genDiagnosticEnvelope().Draw(t, "envelope")
		stage := rapid.SampledFrom([]string{
			FailureStageEnvelopeParse,
			FailureStageDetailParse,
			FailureStageValidation,
		}).Draw(t, "stage")
		msg := GenNonEmptyString().Draw(t, "message")

		// missing_or_invalid_fields is only meaningful for validation failures.
		var missing []string
		if stage == FailureStageValidation {
			missing = rapid.SliceOfN(
				rapid.SampledFrom(RequiredDetailFieldKeys),
				1, len(RequiredDetailFieldKeys),
			).Draw(t, "missing")
		}

		// envelope_parse failures have no parsed envelope available (env == nil);
		// post-envelope stages carry the parsed envelope diagnostics.
		var rec FailureRecord
		if stage == FailureStageEnvelopeParse {
			rec = BuildFailureRecord(stage, msg, nil, nil)
		} else {
			rec = BuildFailureRecord(stage, msg, &env, missing)
		}

		// record_type is always the processing-failure type (Req 8.1, 8.2).
		if rec.RecordType != "aws_health_processing_failure" {
			t.Fatalf("record_type: got %q, want %q", rec.RecordType, "aws_health_processing_failure")
		}
		if rec.FailureStage != stage {
			t.Fatalf("failure_stage: got %q, want %q", rec.FailureStage, stage)
		}

		if stage == FailureStageEnvelopeParse {
			// No envelope diagnostics are available for an envelope_parse
			// failure (Req 8.4).
			if rec.EventBridge != nil {
				t.Fatalf("envelope_parse: expected eventbridge omitted, got %+v", *rec.EventBridge)
			}
		} else {
			// Post-envelope failures include the available diagnostics, each
			// sourced exactly from the parsed envelope (Req 8.4, 2.1, 3.3).
			if rec.EventBridge == nil {
				t.Fatalf("stage %q: expected eventbridge diagnostics, got nil", stage)
			}
			eb := rec.EventBridge
			if eb.ID != env.ID {
				t.Fatalf("eventbridge.id: got %q, want %q", eb.ID, env.ID)
			}
			if eb.Source != env.Source {
				t.Fatalf("eventbridge.source: got %q, want %q", eb.Source, env.Source)
			}
			if eb.DetailType != env.DetailType {
				t.Fatalf("eventbridge.detail_type: got %q, want %q", eb.DetailType, env.DetailType)
			}
			if eb.ReceivingAccount != env.Account {
				t.Fatalf("eventbridge.receiving_account: got %q, want %q (envelope account)", eb.ReceivingAccount, env.Account)
			}
			if eb.DeliveryRegion != env.Region {
				t.Fatalf("eventbridge.delivery_region: got %q, want %q (envelope region)", eb.DeliveryRegion, env.Region)
			}
			if eb.NotificationTime != env.Time {
				t.Fatalf("eventbridge.notification_time: got %q, want %q", eb.NotificationTime, env.Time)
			}
		}

		// Serialize the record and assert it never carries the raw payload.
		data, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("marshal failure record: %v", err)
		}

		// The embedded raw-payload marker must be absent from the serialized
		// failure log (Req 8.4).
		if strings.Contains(string(data), rawPayloadMarker) {
			t.Fatalf("failure record leaked raw payload marker: %s", string(data))
		}

		// No top-level field may carry the raw payload: assert the top-level key
		// set is a subset of the allowed keys (no raw/payload/detail).
		var topLevel map[string]json.RawMessage
		if err := json.Unmarshal(data, &topLevel); err != nil {
			t.Fatalf("unmarshal failure record: %v", err)
		}
		for key := range topLevel {
			if !allowedFailureTopLevelKeys[key] {
				t.Fatalf("unexpected top-level key %q in failure record: %s", key, string(data))
			}
		}
		if _, ok := topLevel["raw"]; ok {
			t.Fatalf("failure record contains disallowed top-level key %q", "raw")
		}
		if _, ok := topLevel["payload"]; ok {
			t.Fatalf("failure record contains disallowed top-level key %q", "payload")
		}
		if _, ok := topLevel["detail"]; ok {
			t.Fatalf("failure record contains disallowed top-level key %q", "detail")
		}
	})
}
