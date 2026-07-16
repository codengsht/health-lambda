package health

import (
	"encoding/json"
	"testing"
)

// TestBuildFailureRecord exercises the failure log record builder (design
// section "9. Failure Log Record Builder", Req 8.1, 8.2, 5.3, 8.4).
//
// It verifies that:
//   - record_type is always aws_health_processing_failure and failure_stage is
//     carried through verbatim.
//   - the eventbridge object is omitted for envelope_parse (env == nil) and
//     present with the envelope diagnostics for detail_parse / validation
//     (Req 8.4).
//   - missing_or_invalid_fields is included only for validation failures with a
//     non-empty list, and omitted otherwise (Req 5.3).
func TestBuildFailureRecord(t *testing.T) {
	// sampleEnvelope is a fully populated envelope used to assert that the
	// eventbridge diagnostics are sourced exactly as on the success record.
	sampleEnvelope := &Envelope{
		ID:         "7bf73129-1428-4cd3-a780-95db273d1602",
		Source:     "aws.health",
		DetailType: "AWS Health Event",
		Account:    "123456789012",
		Region:     "us-east-1",
		Time:       "Mon, 2 Jan 2006 15:04:05 GMT",
	}

	tests := []struct {
		name             string
		stage            string
		msg              string
		env              *Envelope
		missingOrInvalid []string

		wantEventBridge   bool     // expect a non-nil EventBridge / "eventbridge" key present
		wantMissingFields []string // expected MissingOrInvalidFields; nil means the key must be omitted
	}{
		{
			name:            "envelope_parse omits eventbridge",
			stage:           FailureStageEnvelopeParse,
			msg:             "failed to decode envelope",
			env:             nil,
			wantEventBridge: false,
		},
		{
			name:            "detail_parse includes eventbridge diagnostics",
			stage:           FailureStageDetailParse,
			msg:             "detail missing or wrong type",
			env:             sampleEnvelope,
			wantEventBridge: true,
		},
		{
			name:              "validation includes eventbridge and missing_or_invalid_fields",
			stage:             FailureStageValidation,
			msg:               "required fields missing",
			env:               sampleEnvelope,
			missingOrInvalid:  []string{"eventArn", "service"},
			wantEventBridge:   true,
			wantMissingFields: []string{"eventArn", "service"},
		},
		{
			name:             "validation with empty missing slice omits missing_or_invalid_fields",
			stage:            FailureStageValidation,
			msg:              "validation ran",
			env:              sampleEnvelope,
			missingOrInvalid: []string{},
			wantEventBridge:  true,
		},
		{
			name:             "detail_parse never includes missing_or_invalid_fields even when passed",
			stage:            FailureStageDetailParse,
			msg:              "detail parse with fields",
			env:              sampleEnvelope,
			missingOrInvalid: []string{"eventArn"},
			wantEventBridge:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := BuildFailureRecord(tc.stage, tc.msg, tc.env, tc.missingOrInvalid)

			// record_type and failure_stage / message are always present.
			if rec.RecordType != recordTypeFailure {
				t.Errorf("RecordType = %q, want %q", rec.RecordType, recordTypeFailure)
			}
			if rec.RecordType != "aws_health_processing_failure" {
				t.Errorf("RecordType = %q, want %q", rec.RecordType, "aws_health_processing_failure")
			}
			if rec.FailureStage != tc.stage {
				t.Errorf("FailureStage = %q, want %q", rec.FailureStage, tc.stage)
			}
			if rec.Message != tc.msg {
				t.Errorf("Message = %q, want %q", rec.Message, tc.msg)
			}

			// Assert the eventbridge diagnostics on the struct.
			if tc.wantEventBridge {
				if rec.EventBridge == nil {
					t.Fatal("EventBridge = nil, want non-nil diagnostics")
				}
				if rec.EventBridge.ID != tc.env.ID {
					t.Errorf("EventBridge.ID = %q, want %q", rec.EventBridge.ID, tc.env.ID)
				}
				if rec.EventBridge.Source != tc.env.Source {
					t.Errorf("EventBridge.Source = %q, want %q", rec.EventBridge.Source, tc.env.Source)
				}
				if rec.EventBridge.DetailType != tc.env.DetailType {
					t.Errorf("EventBridge.DetailType = %q, want %q", rec.EventBridge.DetailType, tc.env.DetailType)
				}
				// receiving_account is sourced from the envelope account (Req 2.1).
				if rec.EventBridge.ReceivingAccount != tc.env.Account {
					t.Errorf("EventBridge.ReceivingAccount = %q, want %q (from Account)", rec.EventBridge.ReceivingAccount, tc.env.Account)
				}
				// delivery_region is sourced from the envelope region (Req 3.3, 3.4).
				if rec.EventBridge.DeliveryRegion != tc.env.Region {
					t.Errorf("EventBridge.DeliveryRegion = %q, want %q (from Region)", rec.EventBridge.DeliveryRegion, tc.env.Region)
				}
				if rec.EventBridge.NotificationTime != tc.env.Time {
					t.Errorf("EventBridge.NotificationTime = %q, want %q", rec.EventBridge.NotificationTime, tc.env.Time)
				}
			} else if rec.EventBridge != nil {
				t.Errorf("EventBridge = %+v, want nil for stage %q", rec.EventBridge, tc.stage)
			}

			// Assert MissingOrInvalidFields on the struct.
			if tc.wantMissingFields == nil {
				if rec.MissingOrInvalidFields != nil {
					t.Errorf("MissingOrInvalidFields = %v, want nil for stage %q", rec.MissingOrInvalidFields, tc.stage)
				}
			} else {
				if len(rec.MissingOrInvalidFields) != len(tc.wantMissingFields) {
					t.Fatalf("MissingOrInvalidFields = %v, want %v", rec.MissingOrInvalidFields, tc.wantMissingFields)
				}
				for i, f := range tc.wantMissingFields {
					if rec.MissingOrInvalidFields[i] != f {
						t.Errorf("MissingOrInvalidFields[%d] = %q, want %q", i, rec.MissingOrInvalidFields[i], f)
					}
				}
			}

			// Marshal and inspect the emitted JSON to confirm omitempty behaviour
			// (Req 8.4, 5.3). The raw payload must never appear on the record.
			b, err := json.Marshal(rec)
			if err != nil {
				t.Fatalf("failed to marshal FailureRecord: %v", err)
			}
			var m map[string]json.RawMessage
			if err := json.Unmarshal(b, &m); err != nil {
				t.Fatalf("failed to unmarshal emitted JSON: %v", err)
			}

			if _, ok := m["record_type"]; !ok {
				t.Error("emitted JSON missing record_type key")
			}
			if _, ok := m["failure_stage"]; !ok {
				t.Error("emitted JSON missing failure_stage key")
			}

			if _, ok := m["eventbridge"]; ok != tc.wantEventBridge {
				t.Errorf("eventbridge key present = %v, want %v (stage %q)", ok, tc.wantEventBridge, tc.stage)
			}

			wantMissingKey := tc.wantMissingFields != nil
			if _, ok := m["missing_or_invalid_fields"]; ok != wantMissingKey {
				t.Errorf("missing_or_invalid_fields key present = %v, want %v (stage %q)", ok, wantMissingKey, tc.stage)
			}
		})
	}
}
