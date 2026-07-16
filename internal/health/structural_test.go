package health

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// This file contains structural / smoke tests that verify architectural
// commitments of the feature which are better checked by inspection than by
// property-based testing (per the design's Testing Strategy):
//
//   - The handler is registered with a raw json.RawMessage parameter so
//     envelope deserialization happens inside the handler (Req 1.5).
//   - The Notification_Activity_Metric is submitted as a single Datadog
//     distribution sample of value 1 through the injectable emitter seam
//     (Req 7.4).
//   - No DLQ/SQS client is imported or referenced anywhere in the handler path;
//     failure is signaled only by the returned error (Req 8.7).

// Compile-time assertion that Handler is assignable to the raw-payload handler
// signature. If Handler's signature ever drifts from
// func(context.Context, json.RawMessage) error this file will fail to compile
// (Req 1.5).
var _ func(context.Context, json.RawMessage) error = Handler

// TestHandlerSignature asserts, at runtime via reflection, that Handler has the
// raw-payload signature required by Req 1.5: exactly two input parameters
// (context.Context, json.RawMessage) and a single error result. Using
// json.RawMessage (rather than a pre-deserialized typed EventBridge payload)
// ensures envelope deserialization occurs inside the handler and an envelope
// parse failure is observable and loggable (Req 1.5, 1.6).
func TestHandlerSignature(t *testing.T) {
	ht := reflect.TypeOf(Handler)

	if ht.Kind() != reflect.Func {
		t.Fatalf("Handler is not a function, got kind %v", ht.Kind())
	}

	if got := ht.NumIn(); got != 2 {
		t.Fatalf("Handler input parameter count = %d, want 2", got)
	}
	if got := ht.NumOut(); got != 1 {
		t.Fatalf("Handler result count = %d, want 1", got)
	}

	// First parameter must be context.Context.
	ctxType := reflect.TypeOf((*context.Context)(nil)).Elem()
	if in0 := ht.In(0); in0 != ctxType {
		t.Fatalf("Handler first parameter = %v, want context.Context", in0)
	}

	// Second parameter must be exactly json.RawMessage (the raw JSON payload),
	// not a pre-deserialized typed EventBridge struct (Req 1.5).
	rawType := reflect.TypeOf((*json.RawMessage)(nil)).Elem()
	if in1 := ht.In(1); in1 != rawType {
		t.Fatalf("Handler second parameter = %v, want json.RawMessage", in1)
	}

	// Sole result must be error.
	errType := reflect.TypeOf((*error)(nil)).Elem()
	if out0 := ht.Out(0); out0 != errType {
		t.Fatalf("Handler result = %v, want error", out0)
	}
}

// TestMetricDistribution asserts the emitter-call configuration: the
// Notification_Activity_Metric is submitted through the injectable metricFunc
// seam as exactly one distribution sample named "aws.health.issue.received"
// with sample value float64(1) (Req 7.4). Downstream consumers treat this as a
// Datadog distribution sample whose count aggregation represents notification
// activity; documenting that the Lambda submits a single sample of value 1 per
// successful invocation is precisely this call configuration.
func TestMetricDistribution(t *testing.T) {
	// Save and restore the injectable metric seam so this test does not leak
	// state into other tests.
	orig := metricFunc
	defer func() { metricFunc = orig }()

	type call struct {
		name  string
		value float64
		tags  []string
	}
	var calls []call
	metricFunc = func(name string, value float64, tags ...string) {
		calls = append(calls, call{name: name, value: value, tags: append([]string(nil), tags...)})
	}

	// A representative, fully-populated required detail. The specific field
	// values are irrelevant to this smoke test; only the emitter call
	// configuration matters.
	req := DetailRequired{
		EventArn:          "arn:aws:health:us-east-1::event/EXAMPLE",
		CommunicationID:   "abc123",
		Service:           "EC2",
		EventTypeCode:     "AWS_EC2_OPERATIONAL_ISSUE",
		EventTypeCategory: "issue",
		EventScopeCode:    "PUBLIC",
		StatusCode:        "open",
		StartTime:         "Mon, 2 Jan 2006 15:04:05 MST",
		EventRegion:       "us-east-1",
	}

	EmitMetric(req, req.EventRegion)

	// Exactly one distribution sample submitted (Req 7.4).
	if len(calls) != 1 {
		t.Fatalf("expected exactly 1 metric distribution sample, got %d", len(calls))
	}
	c := calls[0]

	// Submitted under the Notification_Activity_Metric name.
	if c.name != metricName {
		t.Fatalf("metric name = %q, want %q", c.name, metricName)
	}
	if c.name != "aws.health.issue.received" {
		t.Fatalf("metric name constant = %q, want %q", c.name, "aws.health.issue.received")
	}

	// Submitted as a single distribution sample of value 1 (float64), matching
	// the ddlambda.Metric(metric string, value float64, tags ...string) contract
	// (Req 7.4).
	if c.value != float64(1) {
		t.Fatalf("metric sample value = %v, want float64(1)", c.value)
	}
}

// forbiddenTokens are the case-insensitive substrings that must not appear in
// any import path or identifier on the handler path. Their presence would
// indicate a DLQ/SQS/dead-letter dependency, contradicting Req 8.7 (failure is
// signaled only by the returned error; the Lambda never writes to, creates, or
// manages any dead-letter queue).
var forbiddenTokens = []string{"sqs", "deadletter", "dlq"}

// TestNoDLQ asserts, by inspecting the source of the handler path, that no
// DLQ/SQS client is imported or referenced (Req 8.7). It parses every
// non-test Go source file of package health (working dir = internal/health)
// plus cmd/lambda/main.go and scans import paths and identifiers for the
// forbidden tokens. Comments are intentionally ignored — the package doc and
// main.go comments legitimately mention "DLQ/SQS" while describing the
// no-DLQ commitment — so the scan uses the parsed AST (imports + identifiers)
// rather than raw text.
func TestNoDLQ(t *testing.T) {
	// Collect the source files on the handler path. Working directory is the
	// package dir internal/health.
	healthFiles, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("globbing package health sources: %v", err)
	}

	var files []string
	for _, f := range healthFiles {
		if strings.HasSuffix(f, "_test.go") {
			continue // exclude test files, including this one
		}
		files = append(files, f)
	}
	// main.go lives two directories up from internal/health.
	files = append(files, filepath.Join("..", "..", "cmd", "lambda", "main.go"))

	if len(files) < 2 {
		t.Fatalf("expected to scan at least the package sources and main.go, found %d files", len(files))
	}

	fset := token.NewFileSet()
	for _, path := range files {
		// Parse syntax only (no comments) so doc/comment mentions of DLQ/SQS do
		// not cause false positives.
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", path, err)
		}

		// 1) Import paths must not reference an SQS / dead-letter client.
		for _, imp := range f.Imports {
			raw := strings.ToLower(strings.Trim(imp.Path.Value, `"`))
			for _, tok := range forbiddenTokens {
				if strings.Contains(raw, tok) {
					t.Errorf("%s imports %q which references forbidden token %q (Req 8.7: no DLQ/SQS client on the handler path)", path, imp.Path.Value, tok)
				}
			}
		}

		// 2) Identifiers (including selector expressions like client.SendMessage)
		//    must not reference SQS / dead-letter symbols.
		ast.Inspect(f, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.Ident:
				checkForbiddenIdent(t, path, node.Name)
			case *ast.SelectorExpr:
				checkForbiddenIdent(t, path, node.Sel.Name)
			}
			return true
		})
	}
}

// checkForbiddenIdent fails the test if the given identifier name contains any
// forbidden DLQ/SQS token (case-insensitive).
func checkForbiddenIdent(t *testing.T, path, name string) {
	t.Helper()
	lower := strings.ToLower(name)
	for _, tok := range forbiddenTokens {
		if strings.Contains(lower, tok) {
			t.Errorf("%s references identifier %q containing forbidden token %q (Req 8.7: no DLQ/SQS client on the handler path)", path, name, tok)
		}
	}
}
