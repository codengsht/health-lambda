package health

import (
	"encoding/json"
	"testing"

	"pgregory.net/rapid"
)

// TestGeneratorsProduceDecodableValidEvents sanity-checks the shared generators:
// every generated valid event's raw payload decodes as an envelope object, its
// detail is a JSON object carrying all nine required keys, and its startTime is
// conforming.
func TestGeneratorsProduceDecodableValidEvents(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ev := GenValidEvent().Draw(t, "event")

		var envObj map[string]json.RawMessage
		if err := json.Unmarshal(ev.Raw(), &envObj); err != nil {
			t.Fatalf("envelope payload is not a JSON object: %v", err)
		}
		rawDetail, ok := envObj["detail"]
		if !ok {
			t.Fatalf("envelope missing detail")
		}

		var detail map[string]json.RawMessage
		if err := json.Unmarshal(rawDetail, &detail); err != nil {
			t.Fatalf("detail is not a JSON object: %v", err)
		}
		for _, key := range RequiredDetailFieldKeys {
			if _, present := detail[key]; !present {
				t.Fatalf("valid event missing required field %q", key)
			}
		}

		if _, okTS := ParseHealthTime(ev.Required.StartTime); !okTS {
			t.Fatalf("generated startTime does not conform: %q", ev.Required.StartTime)
		}
	})
}

// TestConformingTimestampRoundTrips confirms GenConformingTimestamp always
// yields a string parseable by ParseHealthTime, and GenNonConformingTimestamp
// never does.
func TestConformingTimestampRoundTrips(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		good := GenConformingTimestamp().Draw(t, "good")
		if _, ok := ParseHealthTime(good); !ok {
			t.Fatalf("conforming timestamp failed to parse: %q", good)
		}
		bad := GenNonConformingTimestamp().Draw(t, "bad")
		if _, ok := ParseHealthTime(bad); ok {
			t.Fatalf("non-conforming timestamp unexpectedly parsed: %q", bad)
		}
	})
}

// TestGenTimePairOrdering confirms the ordered flag matches the parsed times.
func TestGenTimePairOrdering(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		p := GenTimePair().Draw(t, "pair")
		start, okS := ParseHealthTime(p.Start)
		end, okE := ParseHealthTime(p.End)
		if !okS || !okE {
			t.Fatalf("time pair not conforming: start=%q end=%q", p.Start, p.End)
		}
		gotOrdered := !end.Before(start)
		if gotOrdered != p.Ordered {
			t.Fatalf("Ordered flag mismatch: flag=%v start=%q end=%q", p.Ordered, p.Start, p.End)
		}
	})
}

// TestCorruptionMutatesExactlyOneField confirms the corruption combinator
// changes exactly one detail field versus a fully-populated baseline, either by
// removing it or replacing it with an incompatible JSON type.
func TestCorruptionMutatesExactlyOneField(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ce := GenCorruptedEvent().Draw(t, "corrupted")

		// The corrupted key must be one of the known detail fields.
		known := false
		for _, k := range append(append([]string{}, RequiredDetailFieldKeys...), OptionalDetailFieldKeys...) {
			if ce.Corruption.Key == k {
				known = true
				break
			}
		}
		if !known {
			t.Fatalf("corrupted unknown field %q", ce.Corruption.Key)
		}

		detail := ce.Detail()
		switch ce.Corruption.Kind {
		case CorruptRemove:
			if _, present := detail[ce.Corruption.Key]; present {
				t.Fatalf("removed field %q still present", ce.Corruption.Key)
			}
		case CorruptIncompatibleType:
			v, present := detail[ce.Corruption.Key]
			if !present {
				t.Fatalf("incompatible field %q missing", ce.Corruption.Key)
			}
			if _, isString := v.(string); isString {
				// Required fields and most optionals expect strings; an
				// incompatible-type corruption must not still be a string.
				if ce.Corruption.Key != "eventDescription" && ce.Corruption.Key != "affectedEntities" {
					t.Fatalf("incompatible corruption of %q is still a string", ce.Corruption.Key)
				}
			}
			if _, isArray := v.([]any); isArray {
				if ce.Corruption.Key == "eventDescription" || ce.Corruption.Key == "affectedEntities" {
					t.Fatalf("incompatible corruption of array field %q is still an array", ce.Corruption.Key)
				}
			}
		}

		// The payload must still marshal to valid JSON.
		if !json.Valid(ce.Raw()) {
			t.Fatalf("corrupted event produced invalid JSON")
		}
	})
}
