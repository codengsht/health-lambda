package health

import (
	"encoding/json"
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for Property 5: No Datadog-reserved
// top-level attributes. It builds a success record from generated valid events,
// serializes it with encoding/json, and asserts the top-level JSON object never
// exposes a Datadog-reserved key (service, status, timestamp) and instead nests
// all Health detail attributes under aws_health and all envelope metadata under
// eventbridge (Req 4.3).

// buildSuccessRecordFromEvent runs a generated valid event through the real
// decode -> compute -> build pipeline (DecodeEnvelope -> DecodeDetail ->
// ComputeDuration -> BuildSuccessRecord) so the assembled SuccessRecord matches
// what the handler would emit. Required fields on a valid event are always
// present and string-typed, so the decode stages never error here.
func buildSuccessRecordFromEvent(t *rapid.T, ev ValidEvent) SuccessRecord {
	env, err := DecodeEnvelope(ev.Raw())
	if err != nil {
		t.Fatalf("DecodeEnvelope failed for a valid event: %v", err)
	}
	req, opt, err := DecodeDetail(env.Detail)
	if err != nil {
		t.Fatalf("DecodeDetail failed for a valid event: %v", err)
	}
	dur := ComputeDuration(req.StatusCode, req.StartTime, opt.endTimeOrEmpty())
	return BuildSuccessRecord(env, req, opt, dur)
}

// endTimeOrEmpty returns the tolerantly-decoded endTime string, or "" when the
// field was absent/null/incompatible. Mirrors how the handler feeds endTime to
// ComputeDuration.
func (o DetailOptional) endTimeOrEmpty() string {
	if o.EndTime == nil {
		return ""
	}
	return *o.EndTime
}

// reservedTopLevelKeys are the Datadog-reserved attribute names that must never
// appear as top-level keys of the serialized success log (Req 4.3).
var reservedTopLevelKeys = []string{"service", "status", "timestamp"}

// TestProperty5NoDatadogReservedTopLevelAttributes verifies that, for any valid
// event, the serialized success record has no top-level key named service,
// status, or timestamp; that aws_health and eventbridge objects are present at
// the top level; and that Health detail attributes (e.g. service, status_code)
// are nested under aws_health rather than promoted to the top level.
//
// Feature: aws-health-event-lambda, Property 5: No Datadog-reserved top-level attributes
//
// Validates: Requirements 4.3
func TestProperty5NoDatadogReservedTopLevelAttributes(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ev := GenValidEvent().Draw(t, "validEvent")

		rec := buildSuccessRecordFromEvent(t, ev)

		encoded, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("marshal success record: %v", err)
		}

		var top map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &top); err != nil {
			t.Fatalf("unmarshal success record into top-level map: %v", err)
		}

		// No Datadog-reserved attribute may appear at the top level (Req 4.3).
		for _, key := range reservedTopLevelKeys {
			if _, present := top[key]; present {
				t.Fatalf("serialized success record has Datadog-reserved top-level key %q: %s", key, encoded)
			}
		}

		// Health attributes nest under aws_health; envelope metadata under
		// eventbridge (Req 4.3).
		awsHealthRaw, ok := top["aws_health"]
		if !ok {
			t.Fatalf("serialized success record missing top-level aws_health key: %s", encoded)
		}
		if _, ok := top["eventbridge"]; !ok {
			t.Fatalf("serialized success record missing top-level eventbridge key: %s", encoded)
		}

		// The Health attributes that collide with Datadog-reserved names must
		// live under aws_health, keyed as service and status_code.
		var awsHealth map[string]json.RawMessage
		if err := json.Unmarshal(awsHealthRaw, &awsHealth); err != nil {
			t.Fatalf("unmarshal aws_health object: %v", err)
		}
		for _, nested := range []string{"service", "status_code"} {
			if _, ok := awsHealth[nested]; !ok {
				t.Fatalf("aws_health object missing nested key %q: %s", nested, awsHealthRaw)
			}
		}
	})
}
