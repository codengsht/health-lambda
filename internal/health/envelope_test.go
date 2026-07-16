package health

import (
	"encoding/json"
	"testing"
)

// TestDecodeEnvelope exercises Stage A envelope decoding (Req 1.6, 8.1).
// DecodeEnvelope must succeed for any top-level JSON object (capturing the
// envelope fields and the raw detail), and must error only when the top-level
// JSON is not parseable as an envelope object. Absent/null detail is deferred
// to Stage B and must NOT fail here (Req 8.1, 8.4).

func TestDecodeEnvelope(t *testing.T) {
	t.Run("valid full envelope captures all fields", func(t *testing.T) {
		raw := json.RawMessage(`{
			"id": "7bf73129-1428-4cd3-a780-95db273d1602",
			"detail-type": "AWS Health Event",
			"source": "aws.health",
			"account": "123456789012",
			"time": "Mon, 2 Jan 2006 15:04:05 GMT",
			"region": "us-east-1",
			"detail": {"eventArn": "arn:aws:health:us-east-1::event/EC2/abc", "service": "EC2"}
		}`)

		env, err := DecodeEnvelope(raw)
		if err != nil {
			t.Fatalf("unexpected error decoding valid envelope: %v", err)
		}

		if env.ID != "7bf73129-1428-4cd3-a780-95db273d1602" {
			t.Errorf("ID = %q, want %q", env.ID, "7bf73129-1428-4cd3-a780-95db273d1602")
		}
		if env.Source != "aws.health" {
			t.Errorf("Source = %q, want %q", env.Source, "aws.health")
		}
		if env.DetailType != "AWS Health Event" {
			t.Errorf("DetailType = %q, want %q", env.DetailType, "AWS Health Event")
		}
		if env.Account != "123456789012" {
			t.Errorf("Account = %q, want %q", env.Account, "123456789012")
		}
		if env.Region != "us-east-1" {
			t.Errorf("Region = %q, want %q", env.Region, "us-east-1")
		}
		if env.Time != "Mon, 2 Jan 2006 15:04:05 GMT" {
			t.Errorf("Time = %q, want %q", env.Time, "Mon, 2 Jan 2006 15:04:05 GMT")
		}

		// The raw detail must be captured verbatim (still a JSON object) so it
		// can be decoded in Stage B.
		if len(env.Detail) == 0 {
			t.Fatal("Detail is empty, want the raw detail object preserved")
		}
		var detail map[string]any
		if err := json.Unmarshal(env.Detail, &detail); err != nil {
			t.Fatalf("captured Detail is not valid JSON: %v", err)
		}
		if got := detail["eventArn"]; got != "arn:aws:health:us-east-1::event/EC2/abc" {
			t.Errorf("Detail.eventArn = %v, want %q", got, "arn:aws:health:us-east-1::event/EC2/abc")
		}
		if got := detail["service"]; got != "EC2" {
			t.Errorf("Detail.service = %v, want %q", got, "EC2")
		}
	})

	t.Run("invalid and non-object JSON returns an error", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
		}{
			{"invalid JSON syntax", `{"id": "abc"`},
			{"empty input", ``},
			{"whitespace only", `   `},
			{"JSON array", `[]`},
			{"JSON string", `"just a string"`},
			{"JSON number", `42`},
			{"JSON boolean true", `true`},
			{"JSON boolean false", `false`},
			{"JSON null", `null`},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				env, err := DecodeEnvelope(json.RawMessage(tc.raw))
				if err == nil {
					t.Fatalf("expected error for %q, got nil (env=%+v)", tc.raw, env)
				}
			})
		}
	})

	t.Run("missing detail does not fail at Stage A", func(t *testing.T) {
		raw := json.RawMessage(`{
			"id": "no-detail",
			"source": "aws.health",
			"account": "123456789012",
			"region": "eu-west-1"
		}`)

		env, err := DecodeEnvelope(raw)
		if err != nil {
			t.Fatalf("unexpected error for envelope with missing detail: %v", err)
		}
		if len(env.Detail) != 0 {
			t.Errorf("Detail = %s, want empty for missing detail", env.Detail)
		}
		// Envelope diagnostics remain available for a downstream detail_parse log.
		if env.ID != "no-detail" {
			t.Errorf("ID = %q, want %q", env.ID, "no-detail")
		}
		if env.Account != "123456789012" {
			t.Errorf("Account = %q, want %q", env.Account, "123456789012")
		}
	})

	t.Run("detail:null does not fail at Stage A", func(t *testing.T) {
		raw := json.RawMessage(`{
			"id": "null-detail",
			"source": "aws.health",
			"account": "123456789012",
			"region": "eu-west-1",
			"detail": null
		}`)

		env, err := DecodeEnvelope(raw)
		if err != nil {
			t.Fatalf("unexpected error for envelope with detail:null: %v", err)
		}
		// A JSON null detail is deferred to Stage B; either an empty RawMessage
		// or a literal "null" is acceptable, but it must not decode to a
		// populated object.
		if len(env.Detail) != 0 && string(env.Detail) != "null" {
			t.Errorf("Detail = %s, want empty or literal null for detail:null", env.Detail)
		}
		if env.ID != "null-detail" {
			t.Errorf("ID = %q, want %q", env.ID, "null-detail")
		}
	})
}
