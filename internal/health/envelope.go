package health

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// DecodeEnvelope is Stage A of the pipeline. It deserializes the top-level
// EventBridge envelope from the raw payload, capturing id, source, detail-type,
// account, region, time, and the raw detail (held as json.RawMessage and
// decoded later in Stage B) (Req 1.6, 8.1, 2.1, 3.3).
//
// It returns an error only when the top-level JSON is not parseable as an
// envelope object (invalid JSON or a non-object such as null, an array, a
// string, a number, or a boolean). An absent, null, or otherwise invalid
// detail does NOT fail here; that determination is deferred to Stage B so the
// parsed envelope diagnostics remain available for a detail_parse failure log
// (Req 8.1, 8.4).
func DecodeEnvelope(raw json.RawMessage) (Envelope, error) {
	// Reject any top-level JSON that is not an object. Unmarshalling non-object
	// scalars/arrays into the struct already errors, but JSON null unmarshals as
	// a no-op; checking for a leading '{' rejects null and empty input too.
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Envelope{}, fmt.Errorf("envelope is not a JSON object")
	}

	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return Envelope{}, fmt.Errorf("decode envelope: %w", err)
	}
	return env, nil
}
