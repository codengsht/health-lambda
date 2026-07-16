package health

import (
	ddlambda "github.com/DataDog/datadog-lambda-go"
)

// metricName is the Notification_Activity_Metric name submitted as a Datadog
// distribution sample (Req 7.1, 7.4).
const metricName = "aws.health.issue.received"

// metricFunc is the injectable seam through which the metric is emitted. It
// defaults to ddlambda.Metric so production code submits to Datadog, while
// tests can substitute a mock to observe the call (Req 7.1). Its signature
// matches ddlambda.Metric(metric string, value float64, tags ...string).
var metricFunc = ddlambda.Metric

// EmitMetric submits exactly one best-effort Notification_Activity_Metric
// sample for a successfully processed event (Req 7.1). It attaches only
// bounded-cardinality tags sourced from the received event — aws_service,
// event_type_category, event_scope_code, health_status (from statusCode), and
// event_region (Req 7.2) — and deliberately excludes eventArn, communicationId,
// the envelope id, and any other per-event unique or unbounded identifier
// (Req 7.3).
//
// Because ddlambda.Metric reports no transport status, metric emission is
// best-effort and never affects the handler result (Req 7.5). Any panic in the
// underlying metric function is recovered and ignored so a metric failure can
// never propagate to the handler.
func EmitMetric(req DetailRequired, eventRegion string) {
	// Best-effort: recover and ignore any panic so metric emission never
	// affects the handler result (Req 7.5).
	defer func() {
		_ = recover()
	}()

	tags := []string{
		"aws_service:" + req.Service,
		"event_type_category:" + req.EventTypeCategory,
		"event_scope_code:" + req.EventScopeCode,
		"health_status:" + req.StatusCode,
		"event_region:" + eventRegion,
	}

	metricFunc(metricName, 1, tags...)
}
