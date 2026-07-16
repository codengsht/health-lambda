package health

// recordTypeSuccess is the top-level record_type for a successfully validated
// event's Structured_Log (Req 4.2).
const recordTypeSuccess = "aws_health_public_issue"

// successMessage is the human-readable message included on every success log
// (Req 4.2). It is intentionally static and free of per-event unbounded values.
const successMessage = "AWS Health public issue event received and processed"

// BuildSuccessRecord assembles the success Structured_Log for a validated event
// (design section "8. Success Log Record Builder").
//
// It sets record_type to aws_health_public_issue and a non-empty, human-readable
// message (Req 4.2). Envelope metadata is placed under eventbridge and Health
// detail attributes under aws_health, avoiding Datadog-reserved top-level
// attributes (Req 4.3).
//
// Field provenance is exact:
//   - eventbridge.receiving_account comes only from the envelope account (Req 2.1,
//     2.2); it is omitted via omitempty when the envelope account is empty (Req 2.6).
//   - eventbridge.delivery_region comes only from the envelope region (Req 3.3) and
//     is never used as the impacted region.
//   - aws_health.event_region comes only from detail.eventRegion (Req 3.1, 3.2);
//     the delivery region never substitutes for it (Req 3.4).
//
// All nine required fields are copied verbatim from req (Req 4.4). Present
// optional fields are carried through as pointers / raw messages so omitempty
// drops absent ones (Req 4.6-4.11). Duration seconds and status are copied from
// dur (Req 6.1).
func BuildSuccessRecord(env Envelope, req DetailRequired, opt DetailOptional, dur DurationResult) SuccessRecord {
	return SuccessRecord{
		RecordType: recordTypeSuccess,
		Message:    successMessage,
		EventBridge: EventBridgeMeta{
			ID:               env.ID,
			Source:           env.Source,
			DetailType:       env.DetailType,
			ReceivingAccount: env.Account, // Req 2.1, 2.2, 2.6 (omitempty)
			DeliveryRegion:   env.Region,  // Req 3.3, 3.4 (never event_region)
			NotificationTime: env.Time,
		},
		AWSHealth: AWSHealth{
			// Required fields, copied verbatim (Req 4.4).
			EventArn:          req.EventArn,
			CommunicationID:   req.CommunicationID,
			Service:           req.Service,
			EventTypeCode:     req.EventTypeCode,
			EventTypeCategory: req.EventTypeCategory,
			EventScopeCode:    req.EventScopeCode,
			StatusCode:        req.StatusCode,
			StartTime:         req.StartTime,
			EventRegion:       req.EventRegion, // only from detail.eventRegion (Req 3.1, 3.2)
			// Optional fields; omitempty drops absent ones (Req 4.6-4.11).
			EndTime:           opt.EndTime,
			LastUpdatedTime:   opt.LastUpdatedTime,
			LatestDescription: opt.LatestDescription,
			AffectedEntities:  opt.AffectedEntities,
			AffectedAccount:   opt.AffectedAccount,
			BackupEvent:       opt.BackupEvent,
			Page:              opt.Page,
			TotalPages:        opt.TotalPages,
			// Duration (Req 6.1).
			DurationSeconds:           dur.Seconds,
			DurationCalculationStatus: dur.Status,
		},
	}
}
