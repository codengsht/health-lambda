package health

// This file provides shared property-test generators and helpers used across
// the health package's property-based tests (pgregory.net/rapid). It produces:
//
//   - Structured valid events plus their raw json.RawMessage EventBridge
//     envelopes (GenValidEvent, GenFullyPopulatedValidEvent).
//   - A status-code generator covering closed/open/upcoming, arbitrary
//     non-empty strings, and the empty string (GenStatusCode), plus a
//     non-empty-only variant used to build valid events (GenNonEmptyStatusCode).
//   - Timestamp generators for conforming and non-conforming strings, and
//     ordered / possibly-unordered start-end pairs (GenConformingTimestamp,
//     GenNonConformingTimestamp, GenOrderedTimePair, GenTimePair).
//   - A corruption combinator that mutates exactly one detail field of a valid
//     event to an incompatible JSON type or removes it (GenCorruptedEvent and
//     the required-only / optional-only variants).
//
// These helpers back the fail-open (Property 7) and fail-closed (Property 11)
// tests as well as the duration/status tests (Properties 12, 13).

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"pgregory.net/rapid"
)

// RequiredDetailFieldKeys are the JSON keys of the nine required detail fields
// (Req 5.1). EventRegion is included; it is validated as a required field.
var RequiredDetailFieldKeys = []string{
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

// OptionalDetailFieldKeys are the JSON keys of the tolerantly-decoded optional
// detail fields (Req 4.6-4.11, 2.3).
var OptionalDetailFieldKeys = []string{
	"endTime",
	"lastUpdatedTime",
	"affectedAccount",
	"eventDescription",
	"affectedEntities",
	"backupEvent",
	"page",
	"totalPages",
}

// tsRangeStart and tsRangeEnd bound generated Unix timestamps to a realistic
// window (epoch .. year ~2100) so formatting/parsing round-trips cleanly.
const (
	tsRangeStart int64 = 0
	tsRangeEnd   int64 = 4102444800 // 2100-01-01T00:00:00Z
)

// ---------------------------------------------------------------------------
// Primitive value generators
// ---------------------------------------------------------------------------

// GenNonEmptyString generates a non-empty, JSON-safe identifier-like string
// suitable for any required string field.
func GenNonEmptyString() *rapid.Generator[string] {
	return rapid.StringMatching(`[A-Za-z0-9_.:/-]{1,40}`)
}

// GenAWSAccountID generates a 12-digit AWS account identifier string
// (matches the format accepted for affectedAccount; Req 2.3).
func GenAWSAccountID() *rapid.Generator[string] {
	return rapid.StringMatching(`[0-9]{12}`)
}

// GenConformingTimestamp generates a timestamp string that parses under
// HealthEventTimeFormat, at whole-second precision (Req 5.2, 6.1).
func GenConformingTimestamp() *rapid.Generator[string] {
	return rapid.Custom(func(t *rapid.T) string {
		secs := rapid.Int64Range(tsRangeStart, tsRangeEnd).Draw(t, "epochSecs")
		return time.Unix(secs, 0).UTC().Format(HealthEventTimeFormat)
	})
}

// GenNonConformingTimestamp generates a string that does NOT parse under
// HealthEventTimeFormat (Req 5.2). It draws from several clearly-invalid shapes
// and filters out any accidental conforming value.
func GenNonConformingTimestamp() *rapid.Generator[string] {
	return rapid.OneOf(
		rapid.Just(""),
		rapid.StringMatching(`[A-Za-z0-9 :,/-]{0,30}`),
		rapid.Custom(func(t *rapid.T) string {
			// RFC3339 is a valid time but a non-conforming layout for AWS Health.
			secs := rapid.Int64Range(tsRangeStart, tsRangeEnd).Draw(t, "rfc3339Secs")
			return time.Unix(secs, 0).UTC().Format(time.RFC3339)
		}),
	).Filter(func(s string) bool {
		_, ok := ParseHealthTime(s)
		return !ok
	})
}

// GenStatusCode generates a statusCode value covering closed/open/upcoming,
// arbitrary non-empty strings, and the empty string.
func GenStatusCode() *rapid.Generator[string] {
	return rapid.OneOf(
		rapid.Just("closed"),
		rapid.Just("open"),
		rapid.Just("upcoming"),
		rapid.Just(""),
		arbitraryStatus(),
	)
}

// GenNonEmptyStatusCode generates a non-empty statusCode (closed/open/upcoming
// or an arbitrary non-empty string). Used when constructing valid events, whose
// statusCode must be present and non-empty.
func GenNonEmptyStatusCode() *rapid.Generator[string] {
	return rapid.OneOf(
		rapid.Just("closed"),
		rapid.Just("open"),
		rapid.Just("upcoming"),
		arbitraryStatus(),
	)
}

// arbitraryStatus generates a non-empty status distinct from the three known
// values, exercising the unsupported_status path (Req 6.6).
func arbitraryStatus() *rapid.Generator[string] {
	return rapid.StringMatching(`[a-z]{3,12}`).Filter(func(s string) bool {
		return s != "closed" && s != "open" && s != "upcoming"
	})
}

// ---------------------------------------------------------------------------
// Timestamp pair generators (duration tests)
// ---------------------------------------------------------------------------

// TimePair holds a start/end timestamp pair for duration tests. When both
// strings are conforming, Ordered reports whether End >= Start.
type TimePair struct {
	Start   string
	End     string
	Ordered bool
}

// GenOrderedTimePair generates a pair of conforming timestamps with
// End >= Start (Ordered == true), for the calculated-duration path (Req 6.1).
func GenOrderedTimePair() *rapid.Generator[TimePair] {
	return rapid.Custom(func(t *rapid.T) TimePair {
		startSecs := rapid.Int64Range(tsRangeStart, tsRangeEnd-100000000).Draw(t, "startSecs")
		delta := rapid.Int64Range(0, 100000000).Draw(t, "delta")
		start := time.Unix(startSecs, 0).UTC()
		end := time.Unix(startSecs+delta, 0).UTC()
		return TimePair{
			Start:   start.Format(HealthEventTimeFormat),
			End:     end.Format(HealthEventTimeFormat),
			Ordered: true,
		}
	})
}

// GenTimePair generates a pair of conforming timestamps that may be ordered
// (End >= Start) or unordered (End < Start), for exercising both the
// calculated and negative_duration paths (Req 6.1, 6.5).
func GenTimePair() *rapid.Generator[TimePair] {
	return rapid.Custom(func(t *rapid.T) TimePair {
		startSecs := rapid.Int64Range(tsRangeStart+100000000, tsRangeEnd-100000000).Draw(t, "startSecs")
		delta := rapid.Int64Range(-100000000, 100000000).Draw(t, "delta")
		start := time.Unix(startSecs, 0).UTC()
		end := time.Unix(startSecs+delta, 0).UTC()
		return TimePair{
			Start:   start.Format(HealthEventTimeFormat),
			End:     end.Format(HealthEventTimeFormat),
			Ordered: delta >= 0,
		}
	})
}

// ---------------------------------------------------------------------------
// Optional-field value generators (valid + incompatible-type)
// ---------------------------------------------------------------------------

// genAnyConformingTS yields a conforming timestamp string as any.
func genAnyConformingTS() *rapid.Generator[any] {
	return rapid.Custom(func(t *rapid.T) any {
		return GenConformingTimestamp().Draw(t, "ts")
	})
}

// genAnyAccountID yields a 12-digit account id string as any.
func genAnyAccountID() *rapid.Generator[any] {
	return rapid.Custom(func(t *rapid.T) any {
		return GenAWSAccountID().Draw(t, "acct")
	})
}

// genAnyBooleanString yields the AWS string representation "true"/"false"
// (no boolean coercion; Req 4.10).
func genAnyBooleanString() *rapid.Generator[any] {
	return rapid.Custom(func(t *rapid.T) any {
		if rapid.Bool().Draw(t, "b") {
			return "true"
		}
		return "false"
	})
}

// genAnyDecimalString yields a decimal string such as "3" (page/totalPages;
// Req 4.10).
func genAnyDecimalString() *rapid.Generator[any] {
	return rapid.Custom(func(t *rapid.T) any {
		return strconv.Itoa(rapid.IntRange(0, 999).Draw(t, "n"))
	})
}

// genAnyDescriptionArray yields a JSON array of {language, latestDescription}
// entries (eventDescription; Req 4.8).
func genAnyDescriptionArray() *rapid.Generator[any] {
	return rapid.Custom(func(t *rapid.T) any {
		n := rapid.IntRange(1, 4).Draw(t, "descN")
		out := make([]any, 0, n)
		for i := 0; i < n; i++ {
			lang := rapid.SampledFrom([]string{"en_US", "ja_JP", "fr_FR"}).Draw(t, fmt.Sprintf("lang%d", i))
			desc := GenNonEmptyString().Draw(t, fmt.Sprintf("desc%d", i))
			out = append(out, map[string]any{
				"language":          lang,
				"latestDescription": desc,
			})
		}
		return out
	})
}

// genAnyEntitiesArray yields a JSON array of affected-entity objects
// (affectedEntities; Req 4.9).
func genAnyEntitiesArray() *rapid.Generator[any] {
	return rapid.Custom(func(t *rapid.T) any {
		n := rapid.IntRange(1, 3).Draw(t, "entN")
		out := make([]any, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, map[string]any{
				"entityValue": GenNonEmptyString().Draw(t, fmt.Sprintf("entVal%d", i)),
				"status":      rapid.SampledFrom([]string{"IMPAIRED", "UNIMPAIRED", "UNKNOWN"}).Draw(t, fmt.Sprintf("entStatus%d", i)),
			})
		}
		return out
	})
}

// genNonStringJSON yields a value whose JSON encoding is NOT a string (number,
// boolean, object, or array). Used to corrupt string-typed fields to an
// incompatible JSON type.
func genNonStringJSON() *rapid.Generator[any] {
	return rapid.OneOf(
		rapid.Custom(func(t *rapid.T) any { return rapid.IntRange(-1000, 1000).Draw(t, "num") }),
		rapid.Custom(func(t *rapid.T) any { return rapid.Bool().Draw(t, "bool") }),
		rapid.Custom(func(t *rapid.T) any {
			return map[string]any{"unexpected": rapid.StringMatching(`[a-z]{0,8}`).Draw(t, "objVal")}
		}),
		rapid.Custom(func(t *rapid.T) any {
			return []any{rapid.IntRange(0, 10).Draw(t, "arrElem")}
		}),
	)
}

// genNonArrayJSON yields a value whose JSON encoding is NOT an array (string,
// number, boolean, or object). Used to corrupt array-typed fields
// (eventDescription, affectedEntities) to an incompatible JSON type.
func genNonArrayJSON() *rapid.Generator[any] {
	return rapid.OneOf(
		rapid.Custom(func(t *rapid.T) any { return rapid.StringMatching(`[a-z]{0,10}`).Draw(t, "str") }),
		rapid.Custom(func(t *rapid.T) any { return rapid.IntRange(-1000, 1000).Draw(t, "num") }),
		rapid.Custom(func(t *rapid.T) any { return rapid.Bool().Draw(t, "bool") }),
		rapid.Custom(func(t *rapid.T) any {
			return map[string]any{"unexpected": rapid.StringMatching(`[a-z]{0,8}`).Draw(t, "objVal")}
		}),
	)
}

// ---------------------------------------------------------------------------
// Valid event generation
// ---------------------------------------------------------------------------

// ValidEvent is a fully-valid EventBridge event produced by the generators. It
// exposes a structured view of the required fields plus the underlying mutable
// map representation used to render raw JSON and to corrupt individual fields.
type ValidEvent struct {
	// Envelope-level captured values.
	ID         string
	Source     string
	DetailType string
	Account    string
	Region     string
	Time       string

	// Required holds the nine required detail fields as a typed struct.
	Required DetailRequired

	// envelope is the full mutable representation (top-level keys plus a
	// "detail" sub-map). detail aliases envelope["detail"].
	envelope map[string]any
	detail   map[string]any
}

// Raw marshals the full EventBridge envelope (including detail) to a
// json.RawMessage payload suitable for feeding the handler / DecodeEnvelope.
func (e ValidEvent) Raw() json.RawMessage {
	b, err := json.Marshal(e.envelope)
	if err != nil {
		panic(fmt.Sprintf("generators: marshal envelope: %v", err))
	}
	return b
}

// DetailRaw marshals just the detail object to a json.RawMessage suitable for
// feeding DecodeDetail.
func (e ValidEvent) DetailRaw() json.RawMessage {
	b, err := json.Marshal(e.detail)
	if err != nil {
		panic(fmt.Sprintf("generators: marshal detail: %v", err))
	}
	return b
}

// Detail returns the underlying mutable detail map (top-level detail keys).
// Mutating the returned map affects this event's rendered JSON.
func (e ValidEvent) Detail() map[string]any { return e.detail }

// Clone returns a deep copy so mutations (e.g. corruption) do not affect the
// original event.
func (e ValidEvent) Clone() ValidEvent {
	env := cloneMap(e.envelope)
	c := e
	c.envelope = env
	c.detail, _ = env["detail"].(map[string]any)
	return c
}

// GenValidEvent generates a valid EventBridge event with all required fields
// populated and each optional field independently randomized across
// present / absent / null / incompatible-type.
func GenValidEvent() *rapid.Generator[ValidEvent] {
	return rapid.Custom(func(t *rapid.T) ValidEvent {
		return buildValidEvent(t, false)
	})
}

// GenFullyPopulatedValidEvent generates a valid event in which every optional
// field is present with a valid value. It is the baseline for the corruption
// combinator so corrupting exactly one field is always meaningful.
func GenFullyPopulatedValidEvent() *rapid.Generator[ValidEvent] {
	return rapid.Custom(func(t *rapid.T) ValidEvent {
		return buildValidEvent(t, true)
	})
}

// optMode enumerates how an optional field is realized in GenValidEvent.
type optMode int

const (
	optPresent optMode = iota
	optAbsent
	optNull
	optIncompatible
)

// buildValidEvent constructs a valid event. When fullyPopulated is true every
// optional field is present with a valid value; otherwise each optional field's
// realization is randomized (present/absent/null/incompatible-type).
func buildValidEvent(t *rapid.T, fullyPopulated bool) ValidEvent {
	req := DetailRequired{
		EventArn:          GenNonEmptyString().Draw(t, "eventArn"),
		CommunicationID:   GenNonEmptyString().Draw(t, "communicationId"),
		Service:           GenNonEmptyString().Draw(t, "service"),
		EventTypeCode:     GenNonEmptyString().Draw(t, "eventTypeCode"),
		EventTypeCategory: GenNonEmptyString().Draw(t, "eventTypeCategory"),
		EventScopeCode:    GenNonEmptyString().Draw(t, "eventScopeCode"),
		StatusCode:        GenNonEmptyStatusCode().Draw(t, "statusCode"),
		StartTime:         GenConformingTimestamp().Draw(t, "startTime"),
		EventRegion:       GenNonEmptyString().Draw(t, "eventRegion"),
	}

	detail := map[string]any{
		"eventArn":          req.EventArn,
		"communicationId":   req.CommunicationID,
		"service":           req.Service,
		"eventTypeCode":     req.EventTypeCode,
		"eventTypeCategory": req.EventTypeCategory,
		"eventScopeCode":    req.EventScopeCode,
		"statusCode":        req.StatusCode,
		"startTime":         req.StartTime,
		"eventRegion":       req.EventRegion,
	}

	setOpt := func(key string, valid, incompatible *rapid.Generator[any]) {
		if fullyPopulated {
			detail[key] = valid.Draw(t, key+"_val")
			return
		}
		v, set := drawOptionalField(t, key, valid, incompatible)
		if set {
			detail[key] = v
		}
	}

	setOpt("endTime", genAnyConformingTS(), genNonStringJSON())
	setOpt("lastUpdatedTime", genAnyConformingTS(), genNonStringJSON())
	setOpt("affectedAccount", genAnyAccountID(), genNonStringJSON())
	setOpt("eventDescription", genAnyDescriptionArray(), genNonArrayJSON())
	setOpt("affectedEntities", genAnyEntitiesArray(), genNonArrayJSON())
	setOpt("backupEvent", genAnyBooleanString(), genNonStringJSON())
	setOpt("page", genAnyDecimalString(), genNonStringJSON())
	setOpt("totalPages", genAnyDecimalString(), genNonStringJSON())

	env := ValidEvent{
		ID:         GenNonEmptyString().Draw(t, "envID"),
		Source:     "aws.health",
		DetailType: "AWS Health Event",
		Account:    GenAWSAccountID().Draw(t, "envAccount"),
		Region:     GenNonEmptyString().Draw(t, "envRegion"),
		Time:       GenConformingTimestamp().Draw(t, "envTime"),
		Required:   req,
	}

	envelope := map[string]any{
		"id":          env.ID,
		"source":      env.Source,
		"detail-type": env.DetailType,
		"account":     env.Account,
		"region":      env.Region,
		"time":        env.Time,
		"detail":      detail,
	}
	env.envelope = envelope
	env.detail = detail
	return env
}

// drawOptionalField realizes one optional field's mode. When set is false the
// caller omits the key entirely (absent). optNull sets a JSON null value.
func drawOptionalField(t *rapid.T, name string, valid, incompatible *rapid.Generator[any]) (value any, set bool) {
	mode := rapid.SampledFrom([]optMode{optPresent, optAbsent, optNull, optIncompatible}).Draw(t, name+"_mode")
	switch mode {
	case optPresent:
		return valid.Draw(t, name+"_present"), true
	case optAbsent:
		return nil, false
	case optNull:
		return nil, true
	case optIncompatible:
		return incompatible.Draw(t, name+"_incompat"), true
	default:
		return nil, false
	}
}

// ---------------------------------------------------------------------------
// Corruption combinator
// ---------------------------------------------------------------------------

// CorruptionKind is how a single field was corrupted.
type CorruptionKind int

const (
	// CorruptRemove removes the field entirely (renders as absent).
	CorruptRemove CorruptionKind = iota
	// CorruptIncompatibleType replaces the field with a value of an
	// incompatible JSON type.
	CorruptIncompatibleType
)

// String renders the corruption kind for test diagnostics.
func (k CorruptionKind) String() string {
	switch k {
	case CorruptRemove:
		return "remove"
	case CorruptIncompatibleType:
		return "incompatible_type"
	default:
		return "unknown"
	}
}

// Corruption records the single mutation applied to a valid event.
type Corruption struct {
	// Field is the JSON key path (detail keys prefixed with "detail.").
	Field string
	// Key is the bare detail key that was corrupted.
	Key string
	// Kind is how the field was corrupted.
	Kind CorruptionKind
	// Required is true when the corrupted field is a required detail field.
	Required bool
}

// CorruptedEvent is a valid event with exactly one detail field corrupted.
type CorruptedEvent struct {
	ValidEvent
	Corruption Corruption
}

// corruptTarget describes a corruptible detail field.
type corruptTarget struct {
	key      string
	required bool
	incompat *rapid.Generator[any]
}

// detailCorruptTargets lists every corruptible detail field with the generator
// that produces an incompatible JSON type for it.
func detailCorruptTargets() []corruptTarget {
	return []corruptTarget{
		// Required (string-typed) fields.
		{"eventArn", true, genNonStringJSON()},
		{"communicationId", true, genNonStringJSON()},
		{"service", true, genNonStringJSON()},
		{"eventTypeCode", true, genNonStringJSON()},
		{"eventTypeCategory", true, genNonStringJSON()},
		{"eventScopeCode", true, genNonStringJSON()},
		{"statusCode", true, genNonStringJSON()},
		{"startTime", true, genNonStringJSON()},
		{"eventRegion", true, genNonStringJSON()},
		// Optional fields.
		{"endTime", false, genNonStringJSON()},
		{"lastUpdatedTime", false, genNonStringJSON()},
		{"affectedAccount", false, genNonStringJSON()},
		{"eventDescription", false, genNonArrayJSON()},
		{"affectedEntities", false, genNonArrayJSON()},
		{"backupEvent", false, genNonStringJSON()},
		{"page", false, genNonStringJSON()},
		{"totalPages", false, genNonStringJSON()},
	}
}

// GenCorruptedEvent generates a fully-populated valid event with exactly one
// detail field (required or optional) corrupted to an incompatible JSON type or
// removed. Backs the fail-open (Property 7) and fail-closed (Property 11) tests.
func GenCorruptedEvent() *rapid.Generator[CorruptedEvent] {
	return genCorruptedEvent(corruptAny)
}

// GenCorruptedRequiredEvent generates a valid event with exactly one required
// detail field corrupted (removed or set to an incompatible type). Backs the
// fail-closed test (Property 11).
func GenCorruptedRequiredEvent() *rapid.Generator[CorruptedEvent] {
	return genCorruptedEvent(corruptRequiredOnly)
}

// GenCorruptedOptionalEvent generates a valid event with exactly one optional
// detail field corrupted (removed or set to an incompatible type). Backs the
// fail-open test (Property 7).
func GenCorruptedOptionalEvent() *rapid.Generator[CorruptedEvent] {
	return genCorruptedEvent(corruptOptionalOnly)
}

// corruptScope selects which subset of fields the combinator may target.
type corruptScope int

const (
	corruptAny corruptScope = iota
	corruptRequiredOnly
	corruptOptionalOnly
)

// genCorruptedEvent builds the corruption combinator for the given scope.
func genCorruptedEvent(scope corruptScope) *rapid.Generator[CorruptedEvent] {
	return rapid.Custom(func(t *rapid.T) CorruptedEvent {
		ev := buildValidEvent(t, true).Clone()

		targets := make([]corruptTarget, 0, len(detailCorruptTargets()))
		for _, tgt := range detailCorruptTargets() {
			switch scope {
			case corruptRequiredOnly:
				if tgt.required {
					targets = append(targets, tgt)
				}
			case corruptOptionalOnly:
				if !tgt.required {
					targets = append(targets, tgt)
				}
			default:
				targets = append(targets, tgt)
			}
		}

		idx := rapid.IntRange(0, len(targets)-1).Draw(t, "targetIdx")
		tgt := targets[idx]
		kind := rapid.SampledFrom([]CorruptionKind{CorruptRemove, CorruptIncompatibleType}).Draw(t, "corruptKind")

		switch kind {
		case CorruptRemove:
			delete(ev.detail, tgt.key)
		case CorruptIncompatibleType:
			ev.detail[tgt.key] = tgt.incompat.Draw(t, tgt.key+"_incompat")
		}

		return CorruptedEvent{
			ValidEvent: ev,
			Corruption: Corruption{
				Field:    "detail." + tgt.key,
				Key:      tgt.key,
				Kind:     kind,
				Required: tgt.required,
			},
		}
	})
}

// ---------------------------------------------------------------------------
// Deep-copy helpers
// ---------------------------------------------------------------------------

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneMap(x)
	case []any:
		s := make([]any, len(x))
		for i := range x {
			s[i] = cloneValue(x[i])
		}
		return s
	default:
		return v
	}
}
