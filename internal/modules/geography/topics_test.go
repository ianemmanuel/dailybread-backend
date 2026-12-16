package geography_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// Every geography topic has a handler (ADR-0003 §9: the outbox dead-letters
// a message whose topic has none). The outbox allows one handler per topic,
// so a second registration panics exactly when New registered the first.
func TestEveryTopicHasAnAcknowledgingHandler(t *testing.T) {
	ob := outbox.New(nil, nil)
	geography.New(nil, geography.Deps{Outbox: ob})
	for _, topic := range []string{geography.TopicCountryChanged, geography.TopicAreaChanged, geography.TopicZoneChanged,
		geography.TopicRestrictionChanged, geography.TopicOutletsLeftOutside} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s has no handler", topic)
				}
			}()
			ob.Handle(topic, func(context.Context, pgx.Tx, outbox.Delivery) error { return nil })
		}()
	}
}
