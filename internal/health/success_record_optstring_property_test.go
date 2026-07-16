package health

import (
	"encoding/json"
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for optional string preservation
// in the success Structured_Log. It exercises Property 8 of the feature design:
// the string-typed optional fields backupEvent, page, and totalPages must flow
// through the decode -> build pipeline verbatim, with no boolean/numeric
// coercion (Req 4.10).

// genOptStringValue draws a value for a string-typed optional field. It covers
// the AWS boolean-string representations ("true"/"false"), decimal strings such
// as "0"/"42", and arbitrary JSON-safe strings. Every drawn value is a JSON
// string, so DecodeDetail must preserve it exactly and never coerce it to a
// boolean or number.
func genOptStringValue() *rapid.Generator[string] {
	return rapid.OneOf(
		rapid.SampledFrom([]string{"true", "false"}),
		// Decimal strings (page / totalPages style), including multi-digit and
		// leading-zero forms that must not be numerically normalized.
		rapid.StringMatching(`0*[0-9]{1,6}`),
		// Arbitrary JSON-safe strings.
		GenNonEmptyString(),
	)
}

// TestProperty8OptionalStringPreservation verifies that when backupEvent, page,
// and totalPages arrive as JSON strings, the success record carries them back
// exactly, with string identity and no boolean/numeric coercion.
//
// The flow mirrors production: a valid required detail plus the three optional
// string fields are marshaled to JSON, decoded via DecodeDetail, and assembled
// with BuildSuccessRecord. The resulting *string fields must equal the input
// strings byte-for-byte.
//
// Feature: aws-health-event-lambda, Property 8: Optional string fields preserved without coercion
//
// Validates: Requirements 4.10
func TestProperty8OptionalStringPreservation(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		// A valid, fully-conforming required detail so DecodeDetail succeeds and
		// the optional fields are the only variable under test.
		req := DetailRequired{
			EventArn:          GenNonEmptyString().Draw(t, "eventArn"),
			CommunicationID:   GenNonEmptyString().Draw(t, "communicationId"),
			Service:           GenNonEmptyString().Draw(t, "service"),
			EventTypeCode:     GenNonEmptyString().Draw(t, "eventTypeCode"),
			EventTypeCategory: GenNonEmptyString().Draw(t, "eventTypeCategory"),
			EventScopeCode:    GenNonEmptyString().Draw(t, "eventScopeCode"),
			StatusCode:        GenNonEmptyStatusCode().Draw(t, "statusCode"),
			StartTime:         GenConformingTimestamp().Draw(t, "startTime"),
			EventRegion:       GenNonEmptyString().Draw(t, "eventRegion"),
		}

		backupEvent := genOptStringValue().Draw(t, "backupEvent")
		page := genOptStringValue().Draw(t, "page")
		totalPages := genOptStringValue().Draw(t, "totalPages")

		// Build the detail object with the required fields (valid) plus the three
		// string-typed optional fields, and marshal it with encoding/json so the
		// values are emitted as JSON strings.
		detail := map[string]any{
			"eventArn":          req.EventArn,
			"communicationId":   req.CommunicationID,
			"service":           req.Service,
			"eventTypeCode":     req.EventTypeCode,
			"eventTypeCategory": req.EventTypeCategory,
			"eventScopeCode":    req.EventScopeCode,
			"statusCode":        req.StatusCode,
			"startTime":         req.StartTime,
			"eventRegion":       req.EventRegion,
			"backupEvent":       backupEvent,
			"page":              page,
			"totalPages":        totalPages,
		}
		rawDetail, err := json.Marshal(detail)
		if err != nil {
			t.Fatalf("marshal detail: %v", err)
		}

		gotReq, opt, err := DecodeDetail(rawDetail)
		if err != nil {
			t.Fatalf("DecodeDetail returned error for valid detail: %v", err)
		}

		dur := ComputeDuration(gotReq.StatusCode, gotReq.StartTime, "")
		rec := BuildSuccessRecord(Envelope{}, gotReq, opt, dur)
		h := rec.AWSHealth

		// Each optional string field must be present and equal to the exact input
		// string (string identity, no coercion to bool/number).
		if h.BackupEvent == nil {
			t.Fatalf("backup_event is nil, want %q", backupEvent)
		}
		if *h.BackupEvent != backupEvent {
			t.Fatalf("backup_event = %q, want %q (no coercion)", *h.BackupEvent, backupEvent)
		}
		if h.Page == nil {
			t.Fatalf("page is nil, want %q", page)
		}
		if *h.Page != page {
			t.Fatalf("page = %q, want %q (no coercion)", *h.Page, page)
		}
		if h.TotalPages == nil {
			t.Fatalf("total_pages is nil, want %q", totalPages)
		}
		if *h.TotalPages != totalPages {
			t.Fatalf("total_pages = %q, want %q (no coercion)", *h.TotalPages, totalPages)
		}

		// Serialize and confirm the values survive as JSON strings, never as bare
		// booleans or numbers (i.e. the emitted JSON keeps the quotes).
		rawRec, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("marshal success record: %v", err)
		}
		var top struct {
			AWSHealth struct {
				BackupEvent *string `json:"backup_event"`
				Page        *string `json:"page"`
				TotalPages  *string `json:"total_pages"`
			} `json:"aws_health"`
		}
		if err := json.Unmarshal(rawRec, &top); err != nil {
			t.Fatalf("unmarshal success record: %v", err)
		}
		if top.AWSHealth.BackupEvent == nil || *top.AWSHealth.BackupEvent != backupEvent {
			t.Fatalf("serialized backup_event = %v, want %q", top.AWSHealth.BackupEvent, backupEvent)
		}
		if top.AWSHealth.Page == nil || *top.AWSHealth.Page != page {
			t.Fatalf("serialized page = %v, want %q", top.AWSHealth.Page, page)
		}
		if top.AWSHealth.TotalPages == nil || *top.AWSHealth.TotalPages != totalPages {
			t.Fatalf("serialized total_pages = %v, want %q", top.AWSHealth.TotalPages, totalPages)
		}
	})
}
