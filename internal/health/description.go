package health

import "encoding/json"

// descriptionEntry is a single element of the eventDescription array as
// delivered by AWS Health. Only language and latestDescription are relevant to
// selection (Req 4.8).
type descriptionEntry struct {
	Language          string `json:"language"`
	LatestDescription string `json:"latestDescription"`
}

// SelectLatestDescription interprets rawEventDescription as an array of
// {language, latestDescription} entries and selects the latest update text
// per Req 4.8:
//
//   - the first entry whose language == "en_US" and whose latestDescription is
//     non-empty, if one exists; otherwise
//   - the first entry with any non-empty latestDescription.
//
// It returns ("", false) when no suitable entry exists or when the field is
// absent, null, or malformed (e.g. not an array). Decoding is fail-open: any
// unmarshal error yields ("", false) rather than an error, and only the latest
// update text is captured — never a cumulative history.
func SelectLatestDescription(rawEventDescription json.RawMessage) (string, bool) {
	if len(rawEventDescription) == 0 {
		return "", false
	}

	var entries []descriptionEntry
	if err := json.Unmarshal(rawEventDescription, &entries); err != nil {
		// Non-array or otherwise schema-incompatible input is dropped.
		return "", false
	}

	// Preferred: first en_US entry with a non-empty latestDescription.
	for _, e := range entries {
		if e.Language == "en_US" && e.LatestDescription != "" {
			return e.LatestDescription, true
		}
	}

	// Fallback: first entry with any non-empty latestDescription.
	for _, e := range entries {
		if e.LatestDescription != "" {
			return e.LatestDescription, true
		}
	}

	return "", false
}
