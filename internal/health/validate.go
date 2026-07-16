package health

// This file implements Stage C of the pipeline: required-field validation
// (Req 5). It checks the 9 required Health_Event_Detail fields for presence and
// a non-empty value, and verifies that startTime parses under
// HealthEventTimeFormat. It returns the complete list of every failed field in a
// deterministic order and never inspects optional fields (Req 5.1, 5.2, 5.3,
// 5.6, 3.5).

// Validate checks the 9 required fields for presence and non-empty value, and
// that startTime parses under HealthEventTimeFormat.
//
// The impacted region is taken from the eventRegion parameter (Event_Region,
// sourced from detail.eventRegion per Req 3.1/3.5) rather than the value on the
// decoded struct, keeping this validator agnostic to how the caller sources the
// region. Failed fields are reported using their AWS JSON key names in
// deterministic order matching the required-field order. An empty value is
// reported as a failure; a startTime that is present but unparseable under
// HealthEventTimeFormat is reported as invalid. The complete list of every
// failed field is returned, not just the first (Req 5.3). Optional fields are
// never inspected (Req 5.6).
func Validate(d DetailRequired, eventRegion string) ValidationResult {
	var failed []string

	if d.EventArn == "" {
		failed = append(failed, "eventArn")
	}
	if d.CommunicationID == "" {
		failed = append(failed, "communicationId")
	}
	if d.Service == "" {
		failed = append(failed, "service")
	}
	if d.EventTypeCode == "" {
		failed = append(failed, "eventTypeCode")
	}
	if d.EventTypeCategory == "" {
		failed = append(failed, "eventTypeCategory")
	}
	if d.EventScopeCode == "" {
		failed = append(failed, "eventScopeCode")
	}
	if d.StatusCode == "" {
		failed = append(failed, "statusCode")
	}
	// startTime: an absent/empty value is a missing failure; a present but
	// unparseable value is an invalid failure (Req 5.2).
	if d.StartTime == "" {
		failed = append(failed, "startTime")
	} else if _, ok := ParseHealthTime(d.StartTime); !ok {
		failed = append(failed, "startTime")
	}
	if eventRegion == "" {
		failed = append(failed, "eventRegion")
	}

	return ValidationResult{MissingOrInvalidFields: failed}
}
