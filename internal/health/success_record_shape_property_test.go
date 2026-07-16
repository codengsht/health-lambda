package health

import (
	"encoding/json"
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for the shape and required-field
// fidelity of the success Structured_Log produced by BuildSuccessRecord. It
// exercises Property 4 of the feature design.

// envelopeFromValidEvent builds an Envelope from the captured envelope-level
// fields of a generated ValidEvent. BuildSuccessRecord reads only these fields
// (Detail is decoded in an earlier stage and is not consulted here).
func envelopeFromValidEvent(e ValidEvent) Envelope {
	return Envelope{
		ID:         e.ID,
		Source:     e.Source,
		DetailType: e.DetailType,
		Account:    e.Account,
		Region:     e.Region,
		Time:       e.Time,
	}
}

// TestProperty4SuccessRecordShapeAndFidelity verifies that for any valid event
// the success record has record_type == "aws_health_public_issue", a non-empty
// message, an eventbridge object, and an aws_health object whose nine required
// fields equal the corresponding input DetailRequired fields.
//
// Feature: aws-health-event-lambda, Property 4: Success record shape and required-field fidelity
//
// Validates: Requirements 3.2, 4.2, 4.4
func TestProperty4SuccessRecordShapeAndFidelity(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ev := GenValidEvent().Draw(t, "validEvent")

		env := envelopeFromValidEvent(ev)
		req := ev.Required
		// Property 4 concerns record shape and required-field fidelity; the
		// optional set and duration classification are exercised by other
		// properties. Compute duration honestly so the record is well-formed.
		dur := ComputeDuration(req.StatusCode, req.StartTime, "")

		rec := BuildSuccessRecord(env, req, DetailOptional{}, dur)

		// Shape: record_type is exactly the success discriminator (Req 4.2).
		if rec.RecordType != "aws_health_public_issue" {
			t.Fatalf("record_type = %q, want %q", rec.RecordType, "aws_health_public_issue")
		}

		// Shape: a non-empty human-readable message (Req 4.2).
		if rec.Message == "" {
			t.Fatalf("message is empty, want non-empty")
		}

		// Required-field fidelity: every one of the nine required fields under
		// aws_health equals the corresponding input field (Req 3.2, 4.4).
		h := rec.AWSHealth
		checks := []struct {
			name string
			got  string
			want string
		}{
			{"event_arn", h.EventArn, req.EventArn},
			{"communication_id", h.CommunicationID, req.CommunicationID},
			{"service", h.Service, req.Service},
			{"event_type_code", h.EventTypeCode, req.EventTypeCode},
			{"event_type_category", h.EventTypeCategory, req.EventTypeCategory},
			{"event_scope_code", h.EventScopeCode, req.EventScopeCode},
			{"status_code", h.StatusCode, req.StatusCode},
			{"start_time", h.StartTime, req.StartTime},
			{"event_region", h.EventRegion, req.EventRegion},
		}
		for _, c := range checks {
			if c.got != c.want {
				t.Fatalf("aws_health.%s = %q, want %q", c.name, c.got, c.want)
			}
		}

		// Structural: an eventbridge object is present and carries the envelope
		// metadata sourced from the input envelope fields.
		if rec.EventBridge.ID != env.ID {
			t.Fatalf("eventbridge.id = %q, want %q", rec.EventBridge.ID, env.ID)
		}

		// Marshal to JSON and confirm the top-level structure: record_type,
		// message, an eventbridge object, and an aws_health object with the
		// nine required keys present and equal to the input.
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("marshal success record: %v", err)
		}
		var top map[string]json.RawMessage
		if err := json.Unmarshal(raw, &top); err != nil {
			t.Fatalf("unmarshal top-level: %v", err)
		}
		if _, ok := top["eventbridge"]; !ok {
			t.Fatalf("serialized record missing top-level eventbridge object")
		}
		awsHealthRaw, ok := top["aws_health"]
		if !ok {
			t.Fatalf("serialized record missing top-level aws_health object")
		}
		var awsHealth map[string]json.RawMessage
		if err := json.Unmarshal(awsHealthRaw, &awsHealth); err != nil {
			t.Fatalf("unmarshal aws_health: %v", err)
		}
		requiredKeys := []string{
			"event_arn", "communication_id", "service", "event_type_code",
			"event_type_category", "event_scope_code", "status_code",
			"start_time", "event_region",
		}
		for _, k := range requiredKeys {
			if _, ok := awsHealth[k]; !ok {
				t.Fatalf("serialized aws_health missing required key %q", k)
			}
		}
	})
}
