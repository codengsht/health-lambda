package health

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
)

// awsAccountFormat matches the 12-digit AWS account identifier format accepted
// for the optional affectedAccount field (Req 2.3, 2.4). Values that are not a
// JSON string of exactly 12 digits are dropped.
var awsAccountFormat = regexp.MustCompile(`^[0-9]{12}$`)

// DecodeDetail is Stage B of the pipeline. It decodes the Health_Event_Detail
// from the raw detail captured by Stage A, applying two distinct policies:
//
//   - Required fields are decoded fail-closed into DetailRequired. If detail is
//     absent, null, or not a JSON object, or if a required field is present with
//     a JSON type incompatible with the schema, DecodeDetail returns a non-nil
//     error which the handler maps to a detail_parse failure (Req 8.2, 4.13,
//     5.1). Absent or empty required string values do NOT error here; they pass
//     through to Stage C validation (Req 5).
//   - Optional fields are decoded fail-open into DetailOptional, dropping any
//     field that is absent, null, or schema-incompatible without failing the
//     event (Req 4.12, 5.6, 8.3). This tolerant decoding is implemented in the
//     optional-field path.
func DecodeDetail(rawDetail json.RawMessage) (DetailRequired, DetailOptional, error) {
	// Confirm detail is present and a JSON object. Reject absent/empty input,
	// JSON null, arrays, and scalars — all of which are detail_parse failures
	// (Req 8.2). Checking for a leading '{' rejects null and empty input, which
	// a plain json.Unmarshal into a struct would otherwise treat as a no-op.
	trimmed := bytes.TrimSpace(rawDetail)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return DetailRequired{}, DetailOptional{}, fmt.Errorf("detail is not a JSON object")
	}

	// Decode required fields fail-closed. Because every field of DetailRequired
	// is a string, a required field arriving with a non-string JSON type (number,
	// boolean, object, array, null) causes json.Unmarshal to return an
	// *json.UnmarshalTypeError, which we surface as a detail_parse failure
	// (Req 4.13, 8.2). Absent/empty string values unmarshal without error and are
	// left for Stage C validation (Req 5).
	var req DetailRequired
	if err := json.Unmarshal(rawDetail, &req); err != nil {
		return DetailRequired{}, DetailOptional{}, fmt.Errorf("decode required detail fields: %w", err)
	}

	opt := decodeOptional(rawDetail)

	return req, opt, nil
}

// decodeOptional performs tolerant (fail-open) decoding of the optional
// Health_Event_Detail fields into DetailOptional. Each optional field is
// decoded individually; a field that is absent, null, or schema-incompatible is
// dropped rather than failing the event (Req 4.12, 5.6, 8.3). This function
// never returns an error: a malformed field only causes that one field to be
// omitted, never a whole-event failure.
//
// Field rules (design "Input: Detail Optional Fields (fail-open, tolerant)"):
//   - endTime, lastUpdatedTime, backupEvent, page, totalPages: accept only a
//     JSON string; preserve it verbatim with no boolean/numeric coercion; any
//     other type / null / absent is dropped (Req 4.6, 4.7, 4.10).
//   - affectedAccount: accept only a JSON string matching the 12-digit AWS
//     account format; non-string, empty, or format-mismatch is dropped
//     (Req 2.3, 2.4, 2.5, 2.7).
//   - eventDescription: run the description selector; set LatestDescription only
//     when it reports a suitable entry (Req 4.8).
//   - affectedEntities: preserve the raw message only when it is a JSON array;
//     anything else is dropped (Req 4.9).
func decodeOptional(rawDetail json.RawMessage) DetailOptional {
	var raw DetailOptionalRaw
	// Fail-open: rawDetail has already been confirmed to be a JSON object by the
	// caller, so this should not error, but a decode failure here simply yields
	// an empty DetailOptional rather than failing the event (Req 4.12, 8.3).
	if err := json.Unmarshal(rawDetail, &raw); err != nil {
		return DetailOptional{}
	}

	var opt DetailOptional

	// String-only fields: preserved verbatim, no coercion (Req 4.6, 4.7, 4.10).
	if s, ok := decodeJSONString(raw.EndTime); ok {
		opt.EndTime = &s
	}
	if s, ok := decodeJSONString(raw.LastUpdatedTime); ok {
		opt.LastUpdatedTime = &s
	}
	if s, ok := decodeJSONString(raw.BackupEvent); ok {
		opt.BackupEvent = &s
	}
	if s, ok := decodeJSONString(raw.Page); ok {
		opt.Page = &s
	}
	if s, ok := decodeJSONString(raw.TotalPages); ok {
		opt.TotalPages = &s
	}

	// affectedAccount: JSON string matching the 12-digit account format only
	// (Req 2.3, 2.4, 2.5, 2.7).
	if s, ok := decodeJSONString(raw.AffectedAccount); ok && awsAccountFormat.MatchString(s) {
		opt.AffectedAccount = &s
	}

	// eventDescription: selector picks the latest update text (Req 4.8).
	if desc, ok := SelectLatestDescription(raw.EventDescription); ok {
		opt.LatestDescription = &desc
	}

	// affectedEntities: preserve the raw array verbatim; drop anything else
	// (Req 4.9).
	if isJSONArray(raw.AffectedEntities) {
		opt.AffectedEntities = raw.AffectedEntities
	}

	return opt
}

// decodeJSONString returns the string value of raw and true only when raw is a
// JSON string. A JSON null, number, boolean, array, object, or absent/empty
// input yields ("", false) so the caller drops the field. The string is
// returned exactly as decoded, with no coercion (Req 4.6, 4.7, 4.10).
func decodeJSONString(raw json.RawMessage) (string, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", false
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

// isJSONArray reports whether raw is a well-formed JSON array. Leading
// whitespace is tolerated; null, objects, and scalars are rejected so only true
// arrays are preserved for affectedEntities (Req 4.9).
func isJSONArray(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return false
	}
	return json.Valid(trimmed)
}
