package health

import (
	"reflect"
	"testing"
)

// validStartTime is a concrete timestamp that conforms to
// HealthEventTimeFormat ("Mon, 2 Jan 2006 15:04:05 MST"), so a DetailRequired
// carrying it passes the startTime parse check in Validate.
const validStartTime = "Wed, 31 Oct 2018 03:56:40 GMT"

// validDetail returns a DetailRequired with every required field populated and
// a startTime that parses under HealthEventTimeFormat. Tests mutate a single
// field (or the eventRegion argument) to exercise individual failures.
func validDetail() DetailRequired {
	return DetailRequired{
		EventArn:          "arn:aws:health:us-east-1::event/SERVICE/EVENT_TYPE/EVENT_ID",
		CommunicationID:   "abcd1234-communication-id",
		Service:           "EC2",
		EventTypeCode:     "AWS_EC2_OPERATIONAL_ISSUE",
		EventTypeCategory: "issue",
		EventScopeCode:    "PUBLIC",
		StatusCode:        "open",
		StartTime:         validStartTime,
		EventRegion:       "us-east-1",
	}
}

// validEventRegion is the region argument passed alongside a valid detail. The
// validator sources the impacted region from this parameter, not d.EventRegion.
const validEventRegion = "us-east-1"

// TestValidateValidInput confirms a fully-valid input with a valid eventRegion
// argument yields no reported fields.
//
// Validates: Requirements 5.1, 5.2, 5.3
func TestValidateValidInput(t *testing.T) {
	got := Validate(validDetail(), validEventRegion)
	if len(got.MissingOrInvalidFields) != 0 {
		t.Fatalf("Validate(valid) = %v, want no failed fields", got.MissingOrInvalidFields)
	}
}

// TestValidateIndividualFieldMissing checks that clearing each required field
// individually (or the eventRegion argument) reports exactly that field. This
// covers both presence/non-empty checks and, for startTime, an empty value.
//
// Validates: Requirements 5.1, 5.2, 5.3
func TestValidateIndividualFieldMissing(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(d *DetailRequired)
		eventRegion string
		wantField   string
	}{
		{
			name:        "eventArn empty",
			mutate:      func(d *DetailRequired) { d.EventArn = "" },
			eventRegion: validEventRegion,
			wantField:   "eventArn",
		},
		{
			name:        "communicationId empty",
			mutate:      func(d *DetailRequired) { d.CommunicationID = "" },
			eventRegion: validEventRegion,
			wantField:   "communicationId",
		},
		{
			name:        "service empty",
			mutate:      func(d *DetailRequired) { d.Service = "" },
			eventRegion: validEventRegion,
			wantField:   "service",
		},
		{
			name:        "eventTypeCode empty",
			mutate:      func(d *DetailRequired) { d.EventTypeCode = "" },
			eventRegion: validEventRegion,
			wantField:   "eventTypeCode",
		},
		{
			name:        "eventTypeCategory empty",
			mutate:      func(d *DetailRequired) { d.EventTypeCategory = "" },
			eventRegion: validEventRegion,
			wantField:   "eventTypeCategory",
		},
		{
			name:        "eventScopeCode empty",
			mutate:      func(d *DetailRequired) { d.EventScopeCode = "" },
			eventRegion: validEventRegion,
			wantField:   "eventScopeCode",
		},
		{
			name:        "statusCode empty",
			mutate:      func(d *DetailRequired) { d.StatusCode = "" },
			eventRegion: validEventRegion,
			wantField:   "statusCode",
		},
		{
			name:        "startTime empty",
			mutate:      func(d *DetailRequired) { d.StartTime = "" },
			eventRegion: validEventRegion,
			wantField:   "startTime",
		},
		{
			name:        "eventRegion empty",
			mutate:      func(d *DetailRequired) {},
			eventRegion: "",
			wantField:   "eventRegion",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := validDetail()
			tt.mutate(&d)

			got := Validate(d, tt.eventRegion)
			want := []string{tt.wantField}
			if !reflect.DeepEqual(got.MissingOrInvalidFields, want) {
				t.Fatalf("Validate() = %v, want %v", got.MissingOrInvalidFields, want)
			}
		})
	}
}

// TestValidateStartTimeUnparseable checks that a startTime that is present but
// does not parse under HealthEventTimeFormat is reported as "startTime".
//
// Validates: Requirements 5.2
func TestValidateStartTimeUnparseable(t *testing.T) {
	unparseable := []string{
		"2018-10-31T03:56:40Z",      // ISO 8601, wrong layout
		"not a timestamp",           // plain words
		"31 Oct 2018 03:56:40 GMT",  // missing weekday
		"Wed, 31 Oct 2018 03:56:40", // missing timezone
	}

	for _, ts := range unparseable {
		t.Run(ts, func(t *testing.T) {
			d := validDetail()
			d.StartTime = ts

			got := Validate(d, validEventRegion)
			want := []string{"startTime"}
			if !reflect.DeepEqual(got.MissingOrInvalidFields, want) {
				t.Fatalf("Validate(startTime=%q) = %v, want %v", ts, got.MissingOrInvalidFields, want)
			}
		})
	}
}

// TestValidateAllFieldsFail exercises multiple simultaneous failures: every
// required field is empty and the eventRegion argument is empty. The full list
// of failed fields must be returned in required-field order (not first-only).
//
// Validates: Requirements 5.1, 5.2, 5.3
func TestValidateAllFieldsFail(t *testing.T) {
	got := Validate(DetailRequired{}, "")

	want := []string{
		"eventArn",
		"communicationId",
		"service",
		"eventTypeCode",
		"eventTypeCategory",
		"eventScopeCode",
		"statusCode",
		"startTime",
		"eventRegion",
	}

	if !reflect.DeepEqual(got.MissingOrInvalidFields, want) {
		t.Fatalf("Validate(all empty) = %v, want %v", got.MissingOrInvalidFields, want)
	}
}

// TestValidateMultipleFailuresOrder exercises a subset of simultaneous failures
// (including an unparseable startTime rather than an empty one) and asserts the
// reported fields preserve required-field order.
//
// Validates: Requirements 5.2, 5.3
func TestValidateMultipleFailuresOrder(t *testing.T) {
	d := validDetail()
	d.Service = ""             // -> service
	d.StatusCode = ""          // -> statusCode
	d.StartTime = "not-a-time" // present but unparseable -> startTime

	got := Validate(d, "") // empty eventRegion argument -> eventRegion

	want := []string{"service", "statusCode", "startTime", "eventRegion"}
	if !reflect.DeepEqual(got.MissingOrInvalidFields, want) {
		t.Fatalf("Validate(multiple) = %v, want %v", got.MissingOrInvalidFields, want)
	}
}
