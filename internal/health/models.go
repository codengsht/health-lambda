package health

import "encoding/json"

// This file defines the input and output data models for the decode -> validate
// -> emit pipeline. Input models use pointers / json.RawMessage where tolerant
// decoding is required; output models use pointers + omitempty so absent
// optional fields are omitted from the emitted JSON. JSON tags match the design
// exactly so Health detail fields nest under "aws_health" and envelope fields
// under "eventbridge", avoiding Datadog-reserved top-level attributes (Req 4.3).

// Envelope is the top-level EventBridge event structure delivered to the Lambda.
// Detail is held as json.RawMessage and decoded in Stage B (Req 8.1).
type Envelope struct {
	ID         string          `json:"id"`
	Source     string          `json:"source"`
	DetailType string          `json:"detail-type"`
	Account    string          `json:"account"` // -> Receiving_Account (Req 2.1)
	Region     string          `json:"region"`  // -> Delivery_Region only (Req 3.3, 3.4)
	Time       string          `json:"time"`    // -> notification_time
	Detail     json.RawMessage `json:"detail"`  // decoded in Stage B
}

// DetailRequired holds the required Health_Event_Detail fields (fail-closed).
// A required field arriving with a non-string JSON type causes json.Unmarshal
// into this struct to error, which Stage B maps to a detail_parse failure
// (Req 4.13, 8.2). Absent/empty string values pass Stage B but are caught by
// Stage C validation (Req 5).
type DetailRequired struct {
	EventArn          string `json:"eventArn"`
	CommunicationID   string `json:"communicationId"`
	Service           string `json:"service"`
	EventTypeCode     string `json:"eventTypeCode"`
	EventTypeCategory string `json:"eventTypeCategory"`
	EventScopeCode    string `json:"eventScopeCode"`
	StatusCode        string `json:"statusCode"`
	StartTime         string `json:"startTime"`
	EventRegion       string `json:"eventRegion"`
}

// DetailOptionalRaw captures optional Health_Event_Detail fields as raw messages
// so each can be decoded individually and tolerantly (fail-open) without a bad
// field failing the whole event (Req 4.12, 5.6, 8.3).
type DetailOptionalRaw struct {
	EndTime          json.RawMessage `json:"endTime"`
	LastUpdatedTime  json.RawMessage `json:"lastUpdatedTime"`
	AffectedAccount  json.RawMessage `json:"affectedAccount"`
	EventDescription json.RawMessage `json:"eventDescription"`
	AffectedEntities json.RawMessage `json:"affectedEntities"`
	BackupEvent      json.RawMessage `json:"backupEvent"`
	Page             json.RawMessage `json:"page"`
	TotalPages       json.RawMessage `json:"totalPages"`
}

// DetailOptional is the result of tolerant per-field decoding; each field is
// only set when the corresponding input is present and schema-compatible.
type DetailOptional struct {
	EndTime           *string         // string only (Req 4.6)
	LastUpdatedTime   *string         // string only; non-string dropped (Req 4.7)
	AffectedAccount   *string         // string matching AWS account format only (Req 2.3, 2.5, 2.7)
	LatestDescription *string         // selected en_US/first non-empty (Req 4.8)
	AffectedEntities  json.RawMessage // array preserved as-is (Req 4.9)
	BackupEvent       *string         // string preserved, no coercion (Req 4.10)
	Page              *string         // decimal string preserved (Req 4.10)
	TotalPages        *string         // decimal string preserved (Req 4.10)
}

// EventBridgeMeta is the "eventbridge" object of the emitted log, carrying
// envelope diagnostic metadata (Req 4.5, 8.4).
type EventBridgeMeta struct {
	ID               string `json:"id,omitempty"`
	Source           string `json:"source,omitempty"`
	DetailType       string `json:"detail_type,omitempty"`
	ReceivingAccount string `json:"receiving_account,omitempty"` // Req 2.2, 2.6
	DeliveryRegion   string `json:"delivery_region,omitempty"`   // Req 3.3
	NotificationTime string `json:"notification_time,omitempty"`
}

// AWSHealth is the "aws_health" object of the success log. Required fields are
// always present; optional fields use omitempty so absent values are omitted
// (Req 4.4, 4.6-4.11). Duration fields follow Req 6.
type AWSHealth struct {
	// Required (always present on success) - Req 4.4
	EventArn          string `json:"event_arn"`
	CommunicationID   string `json:"communication_id"`
	Service           string `json:"service"`
	EventTypeCode     string `json:"event_type_code"`
	EventTypeCategory string `json:"event_type_category"`
	EventScopeCode    string `json:"event_scope_code"`
	StatusCode        string `json:"status_code"`
	StartTime         string `json:"start_time"`
	EventRegion       string `json:"event_region"`
	// Optional (omitempty) - Req 4.6-4.11
	EndTime           *string         `json:"end_time,omitempty"`
	LastUpdatedTime   *string         `json:"last_updated_time,omitempty"`
	LatestDescription *string         `json:"latest_description,omitempty"`
	AffectedEntities  json.RawMessage `json:"affected_entities,omitempty"`
	AffectedAccount   *string         `json:"affected_account,omitempty"`
	BackupEvent       *string         `json:"backup_event,omitempty"`
	Page              *string         `json:"page,omitempty"`
	TotalPages        *string         `json:"total_pages,omitempty"`
	// Duration - Req 6
	DurationSeconds           *int64 `json:"duration_seconds,omitempty"`
	DurationCalculationStatus string `json:"duration_calculation_status"`
}

// SuccessRecord is the success Structured_Log emitted for a validated event
// (Req 4.2). Health fields nest under aws_health and envelope fields under
// eventbridge, avoiding Datadog-reserved top-level attributes (Req 4.3).
type SuccessRecord struct {
	RecordType  string          `json:"record_type"` // "aws_health_public_issue"
	Message     string          `json:"message"`
	EventBridge EventBridgeMeta `json:"eventbridge"`
	AWSHealth   AWSHealth       `json:"aws_health"`
}

// FailureRecord is the failure Structured_Log emitted on any failure path
// (Req 8.1, 8.2, 5.3). It never carries the raw payload (Req 8.4); eventbridge
// diagnostics are populated only when the envelope was successfully parsed.
type FailureRecord struct {
	RecordType             string           `json:"record_type"`   // "aws_health_processing_failure"
	FailureStage           string           `json:"failure_stage"` // envelope_parse | detail_parse | validation
	Message                string           `json:"message"`
	EventBridge            *EventBridgeMeta `json:"eventbridge,omitempty"`               // omitted for envelope_parse (Req 8.4)
	MissingOrInvalidFields []string         `json:"missing_or_invalid_fields,omitempty"` // validation only (Req 5.3)
}

// DurationResult is produced by the duration calculator (Req 6). Seconds is set
// only when Status == "calculated".
type DurationResult struct {
	Seconds *int64 // present only when Status == calculated
	Status  string // one of the fixed duration_calculation_status values
}

// ValidationResult is produced by the required-field validator (Stage C, Req 5).
// MissingOrInvalidFields lists every failed required field, not just the first.
type ValidationResult struct {
	MissingOrInvalidFields []string
}
