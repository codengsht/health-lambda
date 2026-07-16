package health

import (
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for the Metric Emitter
// (EmitMetric). It exercises Property 14 of the feature design: on the success
// path exactly one bounded-cardinality metric is submitted and no per-event
// unique/unbounded identifier leaks into the tags.

// recordedMetricCall captures a single invocation of the injectable metricFunc
// seam so the test can assert call count, name, value, and tags.
type recordedMetricCall struct {
	name  string
	value float64
	tags  []string
}

// expectedMetricTagKeys is the exact bounded set of tag keys EmitMetric must
// attach (Req 7.2).
var expectedMetricTagKeys = map[string]bool{
	"aws_service":         true,
	"event_type_category": true,
	"event_scope_code":    true,
	"health_status":       true,
	"event_region":        true,
}

// genMetricInput draws a DetailRequired whose tag-source fields are populated,
// an eventRegion, and three per-event unique identifiers (eventArn,
// communicationId, envelope id) that are guaranteed distinct from every tag
// value so the "no leak" assertion tests EmitMetric's behavior rather than an
// accidental generator collision.
func genMetricInput(t *rapid.T) (req DetailRequired, eventRegion, envID string) {
	req = DetailRequired{
		Service:           GenNonEmptyString().Draw(t, "service"),
		EventTypeCategory: GenNonEmptyString().Draw(t, "eventTypeCategory"),
		EventScopeCode:    GenNonEmptyString().Draw(t, "eventScopeCode"),
		StatusCode:        GenNonEmptyStatusCode().Draw(t, "statusCode"),
		// Remaining required fields populated for realism; not used as tags.
		EventTypeCode: GenNonEmptyString().Draw(t, "eventTypeCode"),
		StartTime:     GenConformingTimestamp().Draw(t, "startTime"),
	}
	eventRegion = GenNonEmptyString().Draw(t, "eventRegion")

	// The set of legitimate tag values. The excluded identifiers must not
	// coincide with any of these so an accidental equality can't mask a real
	// leak.
	tagValues := map[string]bool{
		req.Service:           true,
		req.EventTypeCategory: true,
		req.EventScopeCode:    true,
		req.StatusCode:        true,
		eventRegion:           true,
	}

	// Unbounded-looking identifiers, filtered to be distinct from tag values.
	genExcluded := func(label string) string {
		return rapid.Custom(func(t *rapid.T) string {
			return "excluded-" + label + "-" + GenNonEmptyString().Draw(t, label+"_body")
		}).Filter(func(s string) bool { return !tagValues[s] }).Draw(t, label)
	}

	req.EventArn = genExcluded("eventArn")
	req.CommunicationID = genExcluded("communicationId")
	envID = genExcluded("envId")
	return req, eventRegion, envID
}

// TestProperty14MetricEmittedOnceWithBoundedTags verifies that, using a mock
// emitter, EmitMetric invokes the metric seam exactly once with the metric name
// "aws.health.issue.received" and sample value 1, that the tag key set is
// exactly {aws_service, event_type_category, event_scope_code, health_status,
// event_region} with health_status == statusCode and event_region ==
// eventRegion, and that no tag value equals eventArn, communicationId, or the
// envelope id.
//
// Feature: aws-health-event-lambda, Property 14: Metric emitted exactly once on success with bounded tags
//
// Validates: Requirements 7.1, 7.2, 7.3
func TestProperty14MetricEmittedOnceWithBoundedTags(t *testing.T) {
	// Save and restore the injectable metric seam around the whole check.
	orig := metricFunc
	defer func() { metricFunc = orig }()

	rapid.Check(t, func(t *rapid.T) {
		req, eventRegion, envID := genMetricInput(t)

		// Substitute a mock that records every call.
		var calls []recordedMetricCall
		metricFunc = func(name string, value float64, tags ...string) {
			calls = append(calls, recordedMetricCall{
				name:  name,
				value: value,
				tags:  append([]string(nil), tags...),
			})
		}

		EmitMetric(req, eventRegion)

		// Exactly one call (Req 7.1).
		if len(calls) != 1 {
			t.Fatalf("expected exactly 1 metric call, got %d", len(calls))
		}
		call := calls[0]

		// Name and value (Req 7.1).
		if call.name != metricName {
			t.Fatalf("metric name = %q, want %q", call.name, metricName)
		}
		if call.value != 1 {
			t.Fatalf("metric value = %v, want 1", call.value)
		}

		// Parse tags into a key->value map and assert the exact key set (Req 7.2).
		gotKeys := make(map[string]string, len(call.tags))
		for _, tag := range call.tags {
			parts := strings.SplitN(tag, ":", 2)
			if len(parts) != 2 {
				t.Fatalf("tag %q is not in key:value form", tag)
			}
			key, val := parts[0], parts[1]
			if _, dup := gotKeys[key]; dup {
				t.Fatalf("duplicate tag key %q in %v", key, call.tags)
			}
			gotKeys[key] = val
		}

		if len(gotKeys) != len(expectedMetricTagKeys) {
			t.Fatalf("tag key count = %d %v, want %d %v",
				len(gotKeys), call.tags, len(expectedMetricTagKeys), expectedMetricTagKeys)
		}
		for key := range gotKeys {
			if !expectedMetricTagKeys[key] {
				t.Fatalf("unexpected tag key %q; allowed set is %v", key, expectedMetricTagKeys)
			}
		}

		// Specific value provenance (Req 7.2).
		if gotKeys["health_status"] != req.StatusCode {
			t.Fatalf("health_status tag = %q, want statusCode %q", gotKeys["health_status"], req.StatusCode)
		}
		if gotKeys["event_region"] != eventRegion {
			t.Fatalf("event_region tag = %q, want eventRegion %q", gotKeys["event_region"], eventRegion)
		}
		if gotKeys["aws_service"] != req.Service {
			t.Fatalf("aws_service tag = %q, want service %q", gotKeys["aws_service"], req.Service)
		}
		if gotKeys["event_type_category"] != req.EventTypeCategory {
			t.Fatalf("event_type_category tag = %q, want %q", gotKeys["event_type_category"], req.EventTypeCategory)
		}
		if gotKeys["event_scope_code"] != req.EventScopeCode {
			t.Fatalf("event_scope_code tag = %q, want %q", gotKeys["event_scope_code"], req.EventScopeCode)
		}

		// No tag value equals a per-event unique/unbounded identifier (Req 7.3).
		excluded := map[string]string{
			"eventArn":        req.EventArn,
			"communicationId": req.CommunicationID,
			"envelope id":     envID,
		}
		for _, val := range gotKeys {
			for label, id := range excluded {
				if val == id {
					t.Fatalf("tag value %q equals excluded identifier %s (%q)", val, label, id)
				}
			}
		}
	})
}
