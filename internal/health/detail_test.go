package health

import (
	"encoding/json"
	"testing"
)

// TestDecodeDetail exercises Stage B decoding of Health_Event_Detail, with a
// focus on the tolerant (fail-open) handling of optional fields alongside the
// fail-closed handling of required fields.
//
// Optional-field policy (Req 4.7, 2.5, 2.7, 8.3): a field that is absent, null,
// or arrives with a schema-incompatible JSON type is dropped (left nil) without
// failing the event. String-only fields are preserved verbatim with no
// coercion. affectedAccount is accepted only as a 12-digit string.
//
// Required-field policy (Req 4.13): a required field arriving with a non-string
// JSON type, or a detail that is absent/null/non-object, produces a non-nil
// error which the handler maps to a detail_parse failure.

// detailJSON marshals a detail map into a json.RawMessage for DecodeDetail.
// It fails the test on marshal error so callers can use it inline.
func detailJSON(t *testing.T, detail map[string]any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(detail)
	if err != nil {
		t.Fatalf("failed to marshal detail fixture: %v", err)
	}
	return raw
}

// validRequired returns a detail map populated with all nine required string
// fields so tests can focus on optional-field behavior without tripping the
// required decode.
func validRequired() map[string]any {
	return map[string]any{
		"eventArn":          "arn:aws:health:us-east-1::event/EC2/abc",
		"communicationId":   "comm-1",
		"service":           "EC2",
		"eventTypeCode":     "AWS_EC2_OPERATIONAL_ISSUE",
		"eventTypeCategory": "issue",
		"eventScopeCode":    "PUBLIC",
		"statusCode":        "open",
		"startTime":         "Mon, 2 Jan 2006 15:04:05 GMT",
		"eventRegion":       "us-east-1",
	}
}

func TestDecodeDetail(t *testing.T) {
	// affectedAccount tolerant handling (Req 2.5, 2.7): only a 12-digit string
	// is kept; number/bool/object and format-mismatch strings are dropped
	// without error.
	t.Run("affectedAccount tolerant decoding", func(t *testing.T) {
		cases := []struct {
			name  string
			value any
			want  *string
		}{
			{"number is dropped", 123456789012, nil},
			{"float number is dropped", 1.5, nil},
			{"bool true is dropped", true, nil},
			{"bool false is dropped", false, nil},
			{"object is dropped", map[string]any{"id": "123456789012"}, nil},
			{"array is dropped", []any{"123456789012"}, nil},
			{"null is dropped", nil, nil},
			{"non-12-digit string is dropped", "12345", nil},
			{"13-digit string is dropped", "1234567890123", nil},
			{"alphanumeric string is dropped", "12345678901a", nil},
			{"empty string is dropped", "", nil},
			{"valid 12-digit string is set", "123456789012", strPtr("123456789012")},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				d := validRequired()
				d["affectedAccount"] = tc.value
				_, opt, err := DecodeDetail(detailJSON(t, d))
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				assertStrPtr(t, "AffectedAccount", opt.AffectedAccount, tc.want)
			})
		}
	})

	// lastUpdatedTime tolerant handling (Req 4.7): non-string values are dropped;
	// a string is preserved verbatim.
	t.Run("lastUpdatedTime tolerant decoding", func(t *testing.T) {
		cases := []struct {
			name  string
			value any
			want  *string
		}{
			{"number is dropped", 1717000000, nil},
			{"bool is dropped", true, nil},
			{"object is dropped", map[string]any{"t": "x"}, nil},
			{"array is dropped", []any{"x"}, nil},
			{"null is dropped", nil, nil},
			{"string is preserved", "Tue, 3 Jan 2006 15:04:05 GMT", strPtr("Tue, 3 Jan 2006 15:04:05 GMT")},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				d := validRequired()
				d["lastUpdatedTime"] = tc.value
				_, opt, err := DecodeDetail(detailJSON(t, d))
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				assertStrPtr(t, "LastUpdatedTime", opt.LastUpdatedTime, tc.want)
			})
		}
	})

	// String-only fields preserve their value verbatim with no coercion
	// (Req 4.7, 8.3). backupEvent "true" must stay the string "true", and
	// numeric-looking page/totalPages arriving as non-strings are dropped.
	t.Run("string-only fields preserved verbatim without coercion", func(t *testing.T) {
		d := validRequired()
		d["endTime"] = "Wed, 4 Jan 2006 15:04:05 GMT"
		d["backupEvent"] = "true"
		d["page"] = "1"
		d["totalPages"] = "3"

		_, opt, err := DecodeDetail(detailJSON(t, d))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		assertStrPtr(t, "EndTime", opt.EndTime, strPtr("Wed, 4 Jan 2006 15:04:05 GMT"))
		// No boolean coercion: the string "true" is preserved as a string.
		assertStrPtr(t, "BackupEvent", opt.BackupEvent, strPtr("true"))
		assertStrPtr(t, "Page", opt.Page, strPtr("1"))
		assertStrPtr(t, "TotalPages", opt.TotalPages, strPtr("3"))
	})

	t.Run("string-only fields dropped when non-string", func(t *testing.T) {
		d := validRequired()
		d["endTime"] = 12345         // number
		d["backupEvent"] = true      // bool, must NOT coerce to "true"
		d["page"] = 1                // number
		d["totalPages"] = []any{"3"} // array

		_, opt, err := DecodeDetail(detailJSON(t, d))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		assertStrPtr(t, "EndTime", opt.EndTime, nil)
		assertStrPtr(t, "BackupEvent", opt.BackupEvent, nil)
		assertStrPtr(t, "Page", opt.Page, nil)
		assertStrPtr(t, "TotalPages", opt.TotalPages, nil)
	})

	// eventDescription selection (Req 4.8) and affectedEntities preservation
	// (Req 4.9) under tolerant decoding.
	t.Run("eventDescription selection", func(t *testing.T) {
		t.Run("en_US preferred over other languages", func(t *testing.T) {
			d := validRequired()
			d["eventDescription"] = []any{
				map[string]any{"language": "fr_FR", "latestDescription": "bonjour"},
				map[string]any{"language": "en_US", "latestDescription": "latest english"},
			}
			_, opt, err := DecodeDetail(detailJSON(t, d))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertStrPtr(t, "LatestDescription", opt.LatestDescription, strPtr("latest english"))
		})

		t.Run("falls back to first non-empty when no en_US", func(t *testing.T) {
			d := validRequired()
			d["eventDescription"] = []any{
				map[string]any{"language": "de_DE", "latestDescription": ""},
				map[string]any{"language": "fr_FR", "latestDescription": "premier"},
			}
			_, opt, err := DecodeDetail(detailJSON(t, d))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertStrPtr(t, "LatestDescription", opt.LatestDescription, strPtr("premier"))
		})

		t.Run("non-array is dropped", func(t *testing.T) {
			d := validRequired()
			d["eventDescription"] = "not an array"
			_, opt, err := DecodeDetail(detailJSON(t, d))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertStrPtr(t, "LatestDescription", opt.LatestDescription, nil)
		})
	})

	t.Run("affectedEntities preserved only when array", func(t *testing.T) {
		t.Run("array is preserved verbatim", func(t *testing.T) {
			d := validRequired()
			d["affectedEntities"] = []any{
				map[string]any{"entityValue": "i-1234567890abcdef0"},
			}
			_, opt, err := DecodeDetail(detailJSON(t, d))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if opt.AffectedEntities == nil {
				t.Fatal("AffectedEntities = nil, want preserved array")
			}
			if !isJSONArray(opt.AffectedEntities) {
				t.Errorf("AffectedEntities = %s, want a JSON array", opt.AffectedEntities)
			}
			var entities []map[string]any
			if err := json.Unmarshal(opt.AffectedEntities, &entities); err != nil {
				t.Fatalf("preserved AffectedEntities is not a valid array: %v", err)
			}
			if len(entities) != 1 || entities[0]["entityValue"] != "i-1234567890abcdef0" {
				t.Errorf("AffectedEntities = %v, want single entity i-1234567890abcdef0", entities)
			}
		})

		t.Run("non-array is dropped", func(t *testing.T) {
			d := validRequired()
			d["affectedEntities"] = map[string]any{"entityValue": "i-1"}
			_, opt, err := DecodeDetail(detailJSON(t, d))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if opt.AffectedEntities != nil {
				t.Errorf("AffectedEntities = %s, want nil for non-array", opt.AffectedEntities)
			}
		})
	})

	// Required-field fail-closed policy (Req 4.13): a required field with a
	// wrong JSON type produces a non-nil error (detail_parse).
	t.Run("required field wrong type errors", func(t *testing.T) {
		cases := []struct {
			name  string
			field string
			value any
		}{
			{"service as number", "service", 42},
			{"eventArn as bool", "eventArn", true},
			{"statusCode as object", "statusCode", map[string]any{"x": 1}},
			{"startTime as array", "startTime", []any{"x"}},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				d := validRequired()
				d[tc.field] = tc.value
				_, _, err := DecodeDetail(detailJSON(t, d))
				if err == nil {
					t.Fatalf("expected detail_parse error for %s, got nil", tc.name)
				}
			})
		}
	})

	// detail absent/null/non-object errors (Req 4.13, 8.2/8.3 boundary).
	t.Run("detail absent, null, or non-object errors", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
		}{
			{"empty input", ``},
			{"whitespace only", `   `},
			{"JSON null", `null`},
			{"JSON array", `[]`},
			{"JSON string", `"detail"`},
			{"JSON number", `42`},
			{"JSON boolean", `true`},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, _, err := DecodeDetail(json.RawMessage(tc.raw))
				if err == nil {
					t.Fatalf("expected error for %q, got nil", tc.raw)
				}
			})
		}
	})

	// A fully-valid detail decodes without error and populates required fields;
	// well-formed optional fields are captured.
	t.Run("fully valid detail populates required and optional fields", func(t *testing.T) {
		d := validRequired()
		d["endTime"] = "Wed, 4 Jan 2006 15:04:05 GMT"
		d["lastUpdatedTime"] = "Tue, 3 Jan 2006 15:04:05 GMT"
		d["affectedAccount"] = "123456789012"
		d["backupEvent"] = "false"
		d["page"] = "2"
		d["totalPages"] = "5"
		d["eventDescription"] = []any{
			map[string]any{"language": "en_US", "latestDescription": "all good"},
		}
		d["affectedEntities"] = []any{map[string]any{"entityValue": "i-1"}}

		req, opt, err := DecodeDetail(detailJSON(t, d))
		if err != nil {
			t.Fatalf("unexpected error for fully valid detail: %v", err)
		}

		if req.EventArn != "arn:aws:health:us-east-1::event/EC2/abc" {
			t.Errorf("EventArn = %q, want the fixture value", req.EventArn)
		}
		if req.Service != "EC2" {
			t.Errorf("Service = %q, want EC2", req.Service)
		}
		if req.StatusCode != "open" {
			t.Errorf("StatusCode = %q, want open", req.StatusCode)
		}

		assertStrPtr(t, "EndTime", opt.EndTime, strPtr("Wed, 4 Jan 2006 15:04:05 GMT"))
		assertStrPtr(t, "LastUpdatedTime", opt.LastUpdatedTime, strPtr("Tue, 3 Jan 2006 15:04:05 GMT"))
		assertStrPtr(t, "AffectedAccount", opt.AffectedAccount, strPtr("123456789012"))
		assertStrPtr(t, "BackupEvent", opt.BackupEvent, strPtr("false"))
		assertStrPtr(t, "Page", opt.Page, strPtr("2"))
		assertStrPtr(t, "TotalPages", opt.TotalPages, strPtr("5"))
		assertStrPtr(t, "LatestDescription", opt.LatestDescription, strPtr("all good"))
		if opt.AffectedEntities == nil {
			t.Error("AffectedEntities = nil, want preserved array")
		}
	})
}

// strPtr returns a pointer to s for building expected optional values.
func strPtr(s string) *string { return &s }

// assertStrPtr compares an optional *string field against an expected value,
// treating nil as "field dropped".
func assertStrPtr(t *testing.T, name string, got, want *string) {
	t.Helper()
	switch {
	case want == nil && got == nil:
		return
	case want == nil && got != nil:
		t.Errorf("%s = %q, want nil (dropped)", name, *got)
	case want != nil && got == nil:
		t.Errorf("%s = nil, want %q", name, *want)
	case *got != *want:
		t.Errorf("%s = %q, want %q", name, *got, *want)
	}
}
