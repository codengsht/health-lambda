// Command lambda is the AWS Lambda entrypoint for the AWS Health Event handler.
//
// The handler is registered with a raw json.RawMessage payload so that
// deserialization of the EventBridge envelope happens inside the handler
// (Requirements 1.5, 1.6). Failure is signaled solely by the error returned
// from the handler, which the Lambda service routes to its asynchronous failure
// destination (Requirements 8.6, 8.7); no DLQ/SQS client is imported or invoked
// anywhere in the handler path.
package main

import (
	ddlambda "github.com/DataDog/datadog-lambda-go"
	"github.com/aws/aws-lambda-go/lambda"

	"github.com/frknio/aws-health-event-lambda/internal/health"
)

func main() {
	// Register the real handler. WrapFunction preserves the
	// func(context.Context, json.RawMessage) error signature so envelope
	// deserialization happens inside health.Handler, while keeping ddlambda
	// metric submission active (Req 1.5, 8.6, 8.7).
	lambda.Start(ddlambda.WrapFunction(health.Handler, nil))
}
