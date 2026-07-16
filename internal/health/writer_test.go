package health

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// This file contains standard Go unit tests for the Log Writer (WriteLine).
// It complements the property-based single-physical-line test in
// writer_singleline_property_test.go with concrete example and failure cases.
//
// Coverage:
//   - Normal record round-trips to valid JSON with exactly one trailing '\n'
//     (Req 4.1).
//   - A write failure surfaces as a non-nil error (drives Req 4.14).
//   - A marshal failure surfaces as a non-nil error (drives Req 4.14).
//   - A partial write (n < len with a nil error) surfaces as a non-nil error.

// errWriter is an io.Writer whose Write always fails. It is used to force the
// write-failure error path of WriteLine.
type errWriter struct{}

var errForcedWrite = errors.New("forced write failure")

func (errWriter) Write(p []byte) (int, error) {
	return 0, errForcedWrite
}

// shortWriter is an io.Writer that reports a successful write of fewer bytes
// than it was given, with a nil error. WriteLine must detect this partial write
// and return an error rather than silently truncating the line.
type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return len(p) - 1, nil
}

// TestWriteLineNormalRecord verifies that writing a well-formed record to a
// bytes.Buffer succeeds, produces valid JSON terminated by exactly one trailing
// newline, and that unmarshaling the trimmed line reproduces the original data
// (Req 4.1).
func TestWriteLineNormalRecord(t *testing.T) {
	account := "123456789012"
	latest := "us-east-1 experiencing elevated error rates"
	record := BuildSuccessRecord(
		Envelope{
			ID:         "1a2b3c4d-0000-1111-2222-333344445555",
			Source:     "aws.health",
			DetailType: "AWS Health Event",
			Account:    account,
			Region:     "us-east-1",
			Time:       "2024-01-02T15:04:05Z",
		},
		DetailRequired{
			EventArn:          "arn:aws:health:us-east-1::event/EC2/AWS_EC2_OPERATIONAL_ISSUE/abc",
			CommunicationID:   "comm-1",
			Service:           "EC2",
			EventTypeCode:     "AWS_EC2_OPERATIONAL_ISSUE",
			EventTypeCategory: "issue",
			EventScopeCode:    "PUBLIC",
			StatusCode:        "open",
			StartTime:         "Tue, 2 Jan 2024 15:04:05 GMT",
			EventRegion:       "us-east-1",
		},
		DetailOptional{
			LatestDescription: &latest,
		},
		DurationResult{
			Status: "not_final",
		},
	)

	var buf bytes.Buffer
	if err := WriteLine(&buf, record); err != nil {
		t.Fatalf("WriteLine returned unexpected error: %v", err)
	}

	out := buf.Bytes()

	// Output must end with exactly one trailing newline and contain no other
	// newline bytes (Req 4.1).
	if len(out) == 0 || out[len(out)-1] != '\n' {
		t.Fatalf("output does not end with a trailing newline: %q", out)
	}
	if got := strings.Count(string(out), "\n"); got != 1 {
		t.Fatalf("expected exactly one newline in output, got %d: %q", got, out)
	}

	trimmed := out[:len(out)-1]
	if !json.Valid(trimmed) {
		t.Fatalf("trimmed output is not valid JSON: %q", trimmed)
	}

	// Unmarshaling the trimmed line must reproduce the original record.
	var got SuccessRecord
	if err := json.Unmarshal(trimmed, &got); err != nil {
		t.Fatalf("failed to unmarshal written line: %v", err)
	}
	if got.RecordType != record.RecordType {
		t.Errorf("record_type mismatch: got %q, want %q", got.RecordType, record.RecordType)
	}
	if got.Message != record.Message {
		t.Errorf("message mismatch: got %q, want %q", got.Message, record.Message)
	}
	if got.EventBridge.ID != record.EventBridge.ID {
		t.Errorf("eventbridge.id mismatch: got %q, want %q", got.EventBridge.ID, record.EventBridge.ID)
	}
	if got.EventBridge.ReceivingAccount != account {
		t.Errorf("eventbridge.receiving_account mismatch: got %q, want %q", got.EventBridge.ReceivingAccount, account)
	}
	if got.AWSHealth.EventArn != record.AWSHealth.EventArn {
		t.Errorf("aws_health.event_arn mismatch: got %q, want %q", got.AWSHealth.EventArn, record.AWSHealth.EventArn)
	}
	if got.AWSHealth.LatestDescription == nil || *got.AWSHealth.LatestDescription != latest {
		t.Errorf("aws_health.latest_description mismatch: got %v, want %q", got.AWSHealth.LatestDescription, latest)
	}
}

// TestWriteLineSimpleStructRoundTrip verifies WriteLine on a minimal ad-hoc
// struct: no error, exactly one trailing newline, and the trimmed line
// unmarshals back to the original data (Req 4.1).
func TestWriteLineSimpleStructRoundTrip(t *testing.T) {
	type sample struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	in := sample{Name: "ec2", Count: 7}

	var buf bytes.Buffer
	if err := WriteLine(&buf, in); err != nil {
		t.Fatalf("WriteLine returned unexpected error: %v", err)
	}

	out := buf.Bytes()
	if len(out) == 0 || out[len(out)-1] != '\n' {
		t.Fatalf("output does not end with a trailing newline: %q", out)
	}
	if got := strings.Count(string(out), "\n"); got != 1 {
		t.Fatalf("expected exactly one newline in output, got %d: %q", got, out)
	}

	var got sample
	if err := json.Unmarshal(out[:len(out)-1], &got); err != nil {
		t.Fatalf("failed to unmarshal written line: %v", err)
	}
	if got != in {
		t.Errorf("round-trip mismatch: got %+v, want %+v", got, in)
	}
}

// TestWriteLineWriteError verifies that when the underlying io.Writer returns an
// error, WriteLine returns a non-nil error (Req 4.14).
func TestWriteLineWriteError(t *testing.T) {
	err := WriteLine(errWriter{}, map[string]any{"ok": true})
	if err == nil {
		t.Fatal("expected a non-nil error when the writer fails, got nil")
	}
	if !errors.Is(err, errForcedWrite) {
		t.Errorf("expected wrapped forced write error, got: %v", err)
	}
}

// TestWriteLineMarshalError verifies that when the record cannot be marshalled
// to JSON, WriteLine returns a non-nil error and writes nothing (Req 4.14).
func TestWriteLineMarshalError(t *testing.T) {
	// A channel value cannot be encoded by encoding/json, forcing a marshal
	// error before any write occurs.
	var buf bytes.Buffer
	err := WriteLine(&buf, map[string]any{"bad": make(chan int)})
	if err == nil {
		t.Fatal("expected a non-nil error when the record cannot be marshalled, got nil")
	}
	if buf.Len() != 0 {
		t.Errorf("expected no bytes written on marshal failure, got %q", buf.Bytes())
	}
}

// TestWriteLinePartialWrite verifies that a writer reporting fewer written bytes
// than provided (with a nil error) still causes WriteLine to return a non-nil
// error rather than silently truncating the line.
func TestWriteLinePartialWrite(t *testing.T) {
	err := WriteLine(shortWriter{}, map[string]any{"ok": true})
	if err == nil {
		t.Fatal("expected a non-nil error on a partial write, got nil")
	}
}
