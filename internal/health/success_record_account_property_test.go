package health

import (
	"encoding/json"
	"testing"

	"pgregory.net/rapid"
)

// This file contains the property-based test for Property 10: Affected/Receiving
// account handling. It builds a Health_Event_Detail whose affectedAccount is
// generated across all relevant shapes (valid 12-digit string, format-mismatch
// string, non-string JSON, absent) paired with an EventBridge envelope whose
// account is either a non-empty identifier or empty. The detail is run through
// the real DecodeDetail -> BuildSuccessRecord pipeline, the SuccessRecord is
// serialized, and the presence/values of eventbridge.receiving_account and
// aws_health.affected_account are inspected (Req 2.2, 2.3, 2.4, 2.6, 4.11).

// affectedAccountVariant describes one realization of detail.affectedAccount
// together with the expected outcome for aws_health.affected_account.
type affectedAccountVariant struct {
	// set reports whether the affectedAccount key is present in the detail JSON.
	set bool
	// value is the value placed under the affectedAccount key when set.
	value any
	// wantPresent reports whether aws_health.affected_account should appear.
	wantPresent bool
	// wantValue is the expected affected_account string when wantPresent.
	wantValue string
}

// genAffectedAccountVariant generates an affectedAccount realization across the
// four relevant shapes:
//   - valid 12-digit string  -> included, equal to the input (Req 2.3, 4.11)
//   - format-mismatch string -> omitted (Req 2.5)
//   - non-string JSON        -> omitted (Req 2.7)
//   - absent                 -> omitted (Req 2.4)
func genAffectedAccountVariant() *rapid.Generator[affectedAccountVariant] {
	return rapid.Custom(func(t *rapid.T) affectedAccountVariant {
		kind := rapid.SampledFrom([]string{"valid", "format_mismatch", "non_string", "absent"}).
			Draw(t, "affectedAccountKind")
		switch kind {
		case "valid":
			acct := GenAWSAccountID().Draw(t, "validAffectedAccount")
			return affectedAccountVariant{set: true, value: acct, wantPresent: true, wantValue: acct}
		case "format_mismatch":
			// A non-empty JSON string that does NOT match the 12-digit format:
			// contains a non-digit, or is a digit string of the wrong length.
			s := rapid.OneOf(
				rapid.StringMatching(`[A-Za-z][A-Za-z0-9-]{0,20}`),
				rapid.StringMatching(`[0-9]{1,11}`),
				rapid.StringMatching(`[0-9]{13,20}`),
			).Filter(func(v string) bool {
				return v != "" && !awsAccountFormat.MatchString(v)
			}).Draw(t, "formatMismatchAccount")
			return affectedAccountVariant{set: true, value: s, wantPresent: false}
		case "non_string":
			v := genNonStringJSON().Draw(t, "nonStringAffectedAccount")
			return affectedAccountVariant{set: true, value: v, wantPresent: false}
		default: // absent
			return affectedAccountVariant{set: false, wantPresent: false}
		}
	})
}

// accountOutcome describes the envelope account and the expected outcome for
// eventbridge.receiving_account.
type accountOutcome struct {
	account     string
	wantPresent bool
}

// genEnvelopeAccount generates the envelope account as either a non-empty
// identifier (receiving_account included, Req 2.2) or the empty string
// (receiving_account omitted, Req 2.6).
func genEnvelopeAccount() *rapid.Generator[accountOutcome] {
	return rapid.Custom(func(t *rapid.T) accountOutcome {
		if rapid.Bool().Draw(t, "envAccountNonEmpty") {
			return accountOutcome{account: GenAWSAccountID().Draw(t, "envAccount"), wantPresent: true}
		}
		return accountOutcome{account: "", wantPresent: false}
	})
}

// buildValidRequiredDetail returns a detail map populated with the nine required
// fields (all present, non-empty, conforming startTime) so DecodeDetail succeeds
// and validation would pass. The affectedAccount key is not set here.
func buildValidRequiredDetail(t *rapid.T) map[string]any {
	return map[string]any{
		"eventArn":          GenNonEmptyString().Draw(t, "eventArn"),
		"communicationId":   GenNonEmptyString().Draw(t, "communicationId"),
		"service":           GenNonEmptyString().Draw(t, "service"),
		"eventTypeCode":     GenNonEmptyString().Draw(t, "eventTypeCode"),
		"eventTypeCategory": GenNonEmptyString().Draw(t, "eventTypeCategory"),
		"eventScopeCode":    GenNonEmptyString().Draw(t, "eventScopeCode"),
		"statusCode":        GenNonEmptyStatusCode().Draw(t, "statusCode"),
		"startTime":         GenConformingTimestamp().Draw(t, "startTime"),
		"eventRegion":       GenNonEmptyString().Draw(t, "eventRegion"),
	}
}

// TestProperty10AffectedReceivingAccountHandling verifies that, for any event,
// eventbridge.receiving_account is included and distinct from
// aws_health.affected_account when the envelope account is non-empty and omitted
// when it is empty; and that aws_health.affected_account is included only when
// detail.affectedAccount is a non-empty string matching the AWS account format
// and omitted otherwise. In all cases decoding/building succeeds (no error).
//
// Feature: aws-health-event-lambda, Property 10: Affected/Receiving account handling
//
// Validates: Requirements 2.2, 2.3, 2.4, 2.6, 4.11
func TestProperty10AffectedReceivingAccountHandling(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		acctOutcome := genEnvelopeAccount().Draw(t, "envelopeAccount")
		variant := genAffectedAccountVariant().Draw(t, "affectedAccountVariant")

		detail := buildValidRequiredDetail(t)
		if variant.set {
			detail["affectedAccount"] = variant.value
		}

		rawDetail, err := json.Marshal(detail)
		if err != nil {
			t.Fatalf("marshal detail: %v", err)
		}

		// DecodeDetail must succeed: the required fields are all valid strings and
		// affectedAccount is an Optional_Field that never fails the event (Req 2.4,
		// 2.5, 2.7, 4.12). Building the record likewise never errors.
		req, opt, err := DecodeDetail(rawDetail)
		if err != nil {
			t.Fatalf("DecodeDetail returned error for a valid detail (affectedAccount kind aside): %v", err)
		}

		env := Envelope{Account: acctOutcome.account}
		dur := ComputeDuration(req.StatusCode, req.StartTime, "")
		rec := BuildSuccessRecord(env, req, opt, dur)

		encoded, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("marshal success record: %v", err)
		}

		var top map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &top); err != nil {
			t.Fatalf("unmarshal top-level record: %v", err)
		}

		// Decode the eventbridge and aws_health sub-objects for key inspection.
		eventbridge := map[string]json.RawMessage{}
		if raw, ok := top["eventbridge"]; ok {
			if err := json.Unmarshal(raw, &eventbridge); err != nil {
				t.Fatalf("unmarshal eventbridge object: %v", err)
			}
		}
		awsHealthRaw, ok := top["aws_health"]
		if !ok {
			t.Fatalf("serialized record missing top-level aws_health object: %s", encoded)
		}
		var awsHealth map[string]json.RawMessage
		if err := json.Unmarshal(awsHealthRaw, &awsHealth); err != nil {
			t.Fatalf("unmarshal aws_health object: %v", err)
		}

		// receiving_account: present and equal to the envelope account when
		// non-empty (Req 2.2); omitted when the envelope account is empty (Req 2.6).
		recvRaw, recvPresent := eventbridge["receiving_account"]
		if recvPresent != acctOutcome.wantPresent {
			t.Fatalf("receiving_account present=%v, want %v (account=%q): %s",
				recvPresent, acctOutcome.wantPresent, acctOutcome.account, encoded)
		}
		if acctOutcome.wantPresent {
			var got string
			if err := json.Unmarshal(recvRaw, &got); err != nil {
				t.Fatalf("unmarshal receiving_account: %v", err)
			}
			if got != acctOutcome.account {
				t.Fatalf("receiving_account = %q, want %q", got, acctOutcome.account)
			}
		}

		// affected_account: present iff affectedAccount was a non-empty 12-digit
		// string; when present it equals the input (Req 2.3, 2.4, 2.5, 2.7, 4.11).
		affRaw, affPresent := awsHealth["affected_account"]
		if affPresent != variant.wantPresent {
			t.Fatalf("affected_account present=%v, want %v (value=%v): %s",
				affPresent, variant.wantPresent, variant.value, encoded)
		}
		if variant.wantPresent {
			var got string
			if err := json.Unmarshal(affRaw, &got); err != nil {
				t.Fatalf("unmarshal affected_account: %v", err)
			}
			if got != variant.wantValue {
				t.Fatalf("affected_account = %q, want %q", got, variant.wantValue)
			}
		}

		// When both are present they are distinct fields: receiving_account lives
		// under eventbridge and affected_account under aws_health, and neither the
		// eventbridge object carries affected_account nor aws_health carries
		// receiving_account (Req 2.2, 2.3).
		if recvPresent && affPresent {
			if _, leaked := eventbridge["affected_account"]; leaked {
				t.Fatalf("affected_account must not appear under eventbridge: %s", encoded)
			}
			if _, leaked := awsHealth["receiving_account"]; leaked {
				t.Fatalf("receiving_account must not appear under aws_health: %s", encoded)
			}
		}
	})
}
