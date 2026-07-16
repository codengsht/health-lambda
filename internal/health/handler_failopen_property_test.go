package health

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for optional-field fail-open
// behavior of the Handler (Property 7). It reuses the shared handler seams
// (withHandlerSeams) from handler_test.go and the shared corruption combinator
// (GenCorruptedOptionalEvent) from generators_test.go — neither is redefined
// here.

// optionalKeyToAWSHealthKey maps a corrupted detail field's bare JSON key to
// the corresponding key under the aws_health object of the success log. The
// eventDescription field surfaces as latest_description (the selected text),
// while every other optional field maps to its snake_case aws_health key.
var optionalKeyToAWSHealthKey = map[string]string{
	"endTime":          "end_time",
	"lastUpdatedTime":  "last_updated_time",
	"affectedAccount":  "affected_account",
	"eventDescription": "latest_description",
	"affectedEntities": "affected_entities",
	"backupEvent":      "backup_event",
	"page":             "page",
	"totalPages":       "total_pages",
}

// TestProperty7OptionalFieldsFailOpen verifies that corrupting any single
// optional detail field (to absent, null, or a schema-incompatible JSON type)
// of an otherwise-valid event is fail-open: the corrupted field is omitted from
// the success log while the invocation still succeeds (returns nil error) and
// emits exactly one success log plus its best-effort metric.
//
// Feature: aws-health-event-lambda, Property 7: Optional fields are fail-open
//
// Validates: Requirements 2.5, 2.7, 4.6, 4.7, 4.9, 4.12, 5.6, 8.3
func TestProperty7OptionalFieldsFailOpen(t *testing.T) {
	seams, restore := withHandlerSeams()
	defer restore()

	rapid.Check(t, func(t *rapid.T) {
		ev := GenCorruptedOptionalEvent().Draw(t, "corruptedOptionalEvent")
		raw := ev.Raw()

		// Reset captured output and the metric-invocation counter so the
		// assertions measure exactly this invocation.
		seams.buf.Reset()
		*seams.metricCalls = 0

		// Fail-open: the invocation must succeed despite the corrupted optional
		// field (Req 4.12, 5.6, 8.3).
		if err := Handler(context.Background(), raw); err != nil {
			t.Fatalf("corruption=%s kind=%s: expected nil error, got %v; input=%q",
				ev.Corruption.Key, ev.Corruption.Kind, err, raw)
		}

		out := seams.buf.Bytes()

		// Exactly one physical telemetry line was written (one '\n', trailing).
		if len(out) == 0 {
			t.Fatalf("corruption=%s kind=%s: handler emitted no telemetry log; input=%q",
				ev.Corruption.Key, ev.Corruption.Kind, raw)
		}
		if n := bytes.Count(out, []byte{'\n'}); n != 1 {
			t.Fatalf("corruption=%s kind=%s: expected exactly one newline (one physical line), got %d; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, n, out)
		}
		if out[len(out)-1] != '\n' {
			t.Fatalf("corruption=%s kind=%s: output does not end with trailing newline; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, out)
		}

		// The single line is a success record and the metric was emitted once.
		var top map[string]json.RawMessage
		if err := json.Unmarshal(out, &top); err != nil {
			t.Fatalf("corruption=%s kind=%s: unmarshal telemetry line: %v; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, err, out)
		}
		var recordType string
		if err := json.Unmarshal(top["record_type"], &recordType); err != nil {
			t.Fatalf("corruption=%s kind=%s: unmarshal record_type: %v; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, err, out)
		}
		if recordType != "aws_health_public_issue" {
			t.Fatalf("corruption=%s kind=%s: record_type = %q, want %q; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, recordType, "aws_health_public_issue", out)
		}
		if *seams.metricCalls != 1 {
			t.Fatalf("corruption=%s kind=%s: metric invoked %d times, want 1",
				ev.Corruption.Key, ev.Corruption.Kind, *seams.metricCalls)
		}

		// The corrupted optional field must be omitted from aws_health.
		awsHealthRaw, ok := top["aws_health"]
		if !ok {
			t.Fatalf("corruption=%s kind=%s: success log missing aws_health object; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, out)
		}
		var awsHealth map[string]json.RawMessage
		if err := json.Unmarshal(awsHealthRaw, &awsHealth); err != nil {
			t.Fatalf("corruption=%s kind=%s: unmarshal aws_health: %v; output=%q",
				ev.Corruption.Key, ev.Corruption.Kind, err, out)
		}

		outKey, mapped := optionalKeyToAWSHealthKey[ev.Corruption.Key]
		if !mapped {
			t.Fatalf("corruption targeted non-optional or unknown key %q; expected an optional field", ev.Corruption.Key)
		}
		if _, present := awsHealth[outKey]; present {
			t.Fatalf("corruption=%s kind=%s: aws_health.%s present, want omitted; aws_health=%s",
				ev.Corruption.Key, ev.Corruption.Kind, outKey, awsHealthRaw)
		}
	})
}
