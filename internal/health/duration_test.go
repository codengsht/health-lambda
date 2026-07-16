package health

import "testing"

// TestComputeDuration covers concrete and boundary cases for ComputeDuration
// with table-driven unit tests (Req 6.1-6.6). It complements the property
// tests in duration_presence_property_test.go and duration_status_property_test.go
// by pinning down specific examples, most importantly the boundary case where
// endTime == startTime yields duration_seconds == 0 with status "calculated".
//
// Validates: Requirements 6.1
func TestComputeDuration(t *testing.T) {
	// Concrete AWS-format timestamps used across the cases below.
	const (
		start       = "Wed, 31 Oct 2018 03:56:40 GMT" // reference start
		startPlus1h = "Wed, 31 Oct 2018 04:56:40 GMT" // start + 3600s
		beforeStart = "Wed, 31 Oct 2018 02:56:40 GMT" // start - 3600s
		unparseable = "not a timestamp"
	)

	// int64Ptr is a small helper so the "want" column can express an expected
	// non-nil *int64 value inline.
	int64Ptr := func(v int64) *int64 { return &v }

	tests := []struct {
		name        string
		statusCode  string
		startTime   string
		endTime     string
		wantStatus  string
		wantSeconds *int64 // nil means duration_seconds must be omitted
	}{
		{
			// Boundary case: a closed interval with endTime == startTime must
			// yield duration_seconds == 0 (not omitted) with status calculated.
			name:        "closed endTime equals startTime yields zero seconds calculated",
			statusCode:  "closed",
			startTime:   start,
			endTime:     start,
			wantStatus:  "calculated",
			wantSeconds: int64Ptr(0),
		},
		{
			// Normal closed interval of exactly one hour.
			name:        "closed one hour interval yields 3600 seconds calculated",
			statusCode:  "closed",
			startTime:   start,
			endTime:     startPlus1h,
			wantStatus:  "calculated",
			wantSeconds: int64Ptr(3600),
		},
		{
			// Closed but endTime missing (empty string treated as missing).
			name:        "closed missing endTime yields missing_end_time",
			statusCode:  "closed",
			startTime:   start,
			endTime:     "",
			wantStatus:  "missing_end_time",
			wantSeconds: nil,
		},
		{
			// Closed but endTime present and unparseable.
			name:        "closed unparseable endTime yields invalid_end_time",
			statusCode:  "closed",
			startTime:   start,
			endTime:     unparseable,
			wantStatus:  "invalid_end_time",
			wantSeconds: nil,
		},
		{
			// Closed with parseable timestamps but endTime < startTime.
			name:        "closed endTime before startTime yields negative_duration",
			statusCode:  "closed",
			startTime:   start,
			endTime:     beforeStart,
			wantStatus:  "negative_duration",
			wantSeconds: nil,
		},
		{
			// Open events are not final; duration is omitted.
			name:        "open status yields not_final",
			statusCode:  "open",
			startTime:   start,
			endTime:     startPlus1h,
			wantStatus:  "not_final",
			wantSeconds: nil,
		},
		{
			// Upcoming events are not final; duration is omitted.
			name:        "upcoming status yields not_final",
			statusCode:  "upcoming",
			startTime:   start,
			endTime:     "",
			wantStatus:  "not_final",
			wantSeconds: nil,
		},
		{
			// Any other non-empty status must not discard the event.
			name:        "arbitrary status yields unsupported_status",
			statusCode:  "archived",
			startTime:   start,
			endTime:     startPlus1h,
			wantStatus:  "unsupported_status",
			wantSeconds: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ComputeDuration(tt.statusCode, tt.startTime, tt.endTime)

			if got.Status != tt.wantStatus {
				t.Errorf("ComputeDuration(%q, %q, %q) Status = %q, want %q",
					tt.statusCode, tt.startTime, tt.endTime, got.Status, tt.wantStatus)
			}

			switch {
			case tt.wantSeconds == nil:
				if got.Seconds != nil {
					t.Errorf("ComputeDuration(%q, %q, %q) Seconds = %d, want nil",
						tt.statusCode, tt.startTime, tt.endTime, *got.Seconds)
				}
			default:
				if got.Seconds == nil {
					t.Fatalf("ComputeDuration(%q, %q, %q) Seconds = nil, want %d",
						tt.statusCode, tt.startTime, tt.endTime, *tt.wantSeconds)
				}
				if *got.Seconds != *tt.wantSeconds {
					t.Errorf("ComputeDuration(%q, %q, %q) Seconds = %d, want %d",
						tt.statusCode, tt.startTime, tt.endTime, *got.Seconds, *tt.wantSeconds)
				}
			}
		})
	}
}
