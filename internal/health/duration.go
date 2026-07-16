package health

// Duration calculation status values (Req 6). Exactly one of these is always
// assigned to DurationResult.Status.
const (
	durationStatusCalculated       = "calculated"
	durationStatusMissingEndTime   = "missing_end_time"
	durationStatusInvalidEndTime   = "invalid_end_time"
	durationStatusNegativeDuration = "negative_duration"
	durationStatusNotFinal         = "not_final"
	durationStatusUnsupported      = "unsupported_status"
)

// ComputeDuration derives aws_health.duration_seconds (optional) and always
// sets aws_health.duration_calculation_status per the design decision table
// (Req 6.1-6.6). It never discards an event: every input produces a
// DurationResult with a defined Status.
//
// Seconds is populated only when statusCode == "closed" with both timestamps
// present, parseable under HealthEventTimeFormat, and endTime >= startTime; it
// is computed as int64(end.Sub(start).Seconds()) (truncation to whole seconds).
func ComputeDuration(statusCode, startTime, endTime string) DurationResult {
	switch statusCode {
	case "closed":
		// Missing / null endTime (empty string is treated as missing).
		if endTime == "" {
			return DurationResult{Status: durationStatusMissingEndTime}
		}
		end, ok := ParseHealthTime(endTime)
		if !ok {
			return DurationResult{Status: durationStatusInvalidEndTime}
		}
		start, ok := ParseHealthTime(startTime)
		if !ok || end.Before(start) {
			// endTime is present and parseable but the interval is not
			// well-ordered (endTime < startTime, or startTime unparseable so
			// the ordering cannot be satisfied).
			return DurationResult{Status: durationStatusNegativeDuration}
		}
		seconds := int64(end.Sub(start).Seconds())
		return DurationResult{Seconds: &seconds, Status: durationStatusCalculated}
	case "open", "upcoming":
		return DurationResult{Status: durationStatusNotFinal}
	default:
		// Any other non-empty (or empty) status value: never discard the event.
		return DurationResult{Status: durationStatusUnsupported}
	}
}
