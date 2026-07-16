package health

import (
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for exact field provenance in the
// success Structured_Log produced by BuildSuccessRecord. It exercises Property 6
// of the feature design.

// TestProperty6FieldProvenanceIsExact verifies that each provenance-sensitive
// output field is sourced from exactly one input location:
//
//   - eventbridge.receiving_account comes only from the envelope account (Req 2.1).
//   - aws_health.event_region comes only from detail.eventRegion (Req 3.1).
//   - eventbridge.delivery_region comes only from the envelope region (Req 3.3).
//
// It deliberately draws distinct random values for envelope.Account,
// envelope.Region, and detail.eventRegion, making Region != EventRegion in many
// cases, and asserts that event_region never takes the envelope region value
// when the two differ (Req 3.4).
//
// Feature: aws-health-event-lambda, Property 6: Field provenance is exact
//
// Validates: Requirements 2.1, 3.1, 3.3, 3.4
func TestProperty6FieldProvenanceIsExact(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		account := GenAWSAccountID().Draw(t, "account")
		region := GenNonEmptyString().Draw(t, "region")
		eventRegion := GenNonEmptyString().Draw(t, "eventRegion")

		env := Envelope{
			ID:         GenNonEmptyString().Draw(t, "id"),
			Source:     "aws.health",
			DetailType: "AWS Health Event",
			Account:    account,
			Region:     region,
			Time:       GenConformingTimestamp().Draw(t, "time"),
		}

		req := DetailRequired{
			EventArn:          GenNonEmptyString().Draw(t, "eventArn"),
			CommunicationID:   GenNonEmptyString().Draw(t, "communicationId"),
			Service:           GenNonEmptyString().Draw(t, "service"),
			EventTypeCode:     GenNonEmptyString().Draw(t, "eventTypeCode"),
			EventTypeCategory: GenNonEmptyString().Draw(t, "eventTypeCategory"),
			EventScopeCode:    GenNonEmptyString().Draw(t, "eventScopeCode"),
			StatusCode:        GenNonEmptyStatusCode().Draw(t, "statusCode"),
			StartTime:         GenConformingTimestamp().Draw(t, "startTime"),
			EventRegion:       eventRegion,
		}

		dur := ComputeDuration(req.StatusCode, req.StartTime, "")

		rec := BuildSuccessRecord(env, req, DetailOptional{}, dur)

		// receiving_account is sourced only from the envelope account (Req 2.1).
		if rec.EventBridge.ReceivingAccount != env.Account {
			t.Fatalf("eventbridge.receiving_account = %q, want envelope.account %q",
				rec.EventBridge.ReceivingAccount, env.Account)
		}

		// delivery_region is sourced only from the envelope region (Req 3.3).
		if rec.EventBridge.DeliveryRegion != env.Region {
			t.Fatalf("eventbridge.delivery_region = %q, want envelope.region %q",
				rec.EventBridge.DeliveryRegion, env.Region)
		}

		// event_region is sourced only from detail.eventRegion (Req 3.1).
		if rec.AWSHealth.EventRegion != req.EventRegion {
			t.Fatalf("aws_health.event_region = %q, want detail.eventRegion %q",
				rec.AWSHealth.EventRegion, req.EventRegion)
		}

		// When the delivery region and the impacted region differ, the impacted
		// region output must never take the envelope delivery region (Req 3.4).
		if env.Region != req.EventRegion && rec.AWSHealth.EventRegion == env.Region {
			t.Fatalf("aws_health.event_region = %q took the envelope delivery region %q",
				rec.AWSHealth.EventRegion, env.Region)
		}
	})
}
