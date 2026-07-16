package health

import "time"

// HealthEventTimeFormat is the AWS Health RFC2822-style timestamp layout used by
// startTime, endTime, and lastUpdatedTime in Health_Event_Detail payloads
// (Health_Event_Time_Format).
const HealthEventTimeFormat = "Mon, 2 Jan 2006 15:04:05 MST"

// ParseHealthTime parses s using HealthEventTimeFormat. It returns (t, true) on
// success and (zero, false) on failure, never panicking. It is used by both the
// required-field validator (for startTime) and the duration calculator (for
// startTime/endTime) (Req 5.2, 6.1).
func ParseHealthTime(s string) (time.Time, bool) {
	t, err := time.Parse(HealthEventTimeFormat, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
