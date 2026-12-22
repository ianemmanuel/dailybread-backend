package review

import (
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The SLA clocks (merchant PLAN 2.2): measured, never judged. They are derived
// from the submissions, decisions and assignments on every read; nothing is
// stored, and no target or breach exists until the business sets one.

// Span is one round as the clocks see it.
type Span struct {
	SubmittedAt time.Time
	// PickedUpAt is when a reviewer first held the case in this round.
	PickedUpAt *time.Time
	// DecidedAt is the round's outcome (approved, rejected, revision asked).
	DecidedAt *time.Time
}

// Who the case waits for.
const (
	WaitingReviewer  = "REVIEWER"
	WaitingApplicant = "APPLICANT"
	WaitingNobody    = "NONE"
)

// Clocks are the elapsed times, in whole seconds, at an instant.
type Clocks struct {
	AsOf      httpx.Time `json:"asOf"`
	WaitingOn string     `json:"waitingOn"`
	// WaitingSince is when the current wait started; null when closed.
	WaitingSince *httpx.Time `json:"waitingSince"`
	// QueueSeconds: submitted, not yet picked up, over every round.
	QueueSeconds int64 `json:"queueSeconds"`
	// ReviewSeconds: picked up, not yet decided, over every round.
	ReviewSeconds int64 `json:"reviewSeconds"`
	// ApplicantSeconds: a revision asked for, not yet resubmitted.
	ApplicantSeconds int64 `json:"applicantSeconds"`
	// TotalSeconds: first submission to the end (or now).
	TotalSeconds int64 `json:"totalSeconds"`
}

func secs(from, to time.Time) int64 {
	if to.Before(from) {
		return 0
	}
	return int64(to.Sub(from) / time.Second)
}

// Measure computes the clocks. closedAt is when the application ended
// (decided or withdrawn), nil while it is open.
func Measure(spans []Span, closedAt *time.Time, now time.Time) Clocks {
	c := Clocks{AsOf: httpx.Time(now), WaitingOn: WaitingNobody}
	if len(spans) == 0 {
		return c
	}
	end := now
	if closedAt != nil {
		end = *closedAt
	}
	for i, s := range spans {
		done := end
		if s.DecidedAt != nil {
			done = *s.DecidedAt
		}
		picked := done
		if s.PickedUpAt != nil && s.PickedUpAt.Before(done) {
			picked = *s.PickedUpAt
			if picked.Before(s.SubmittedAt) { // the reviewer kept the case through the revision
				picked = s.SubmittedAt
			}
		}
		c.QueueSeconds += secs(s.SubmittedAt, picked)
		c.ReviewSeconds += secs(picked, done)
		if s.DecidedAt != nil {
			next := end
			if i+1 < len(spans) {
				next = spans[i+1].SubmittedAt
			}
			c.ApplicantSeconds += secs(*s.DecidedAt, next)
		}
	}
	c.TotalSeconds = secs(spans[0].SubmittedAt, end)
	if closedAt == nil {
		last := spans[len(spans)-1]
		since := httpx.Time(last.SubmittedAt)
		c.WaitingOn = WaitingReviewer
		if last.DecidedAt != nil {
			c.WaitingOn, since = WaitingApplicant, httpx.Time(*last.DecidedAt)
		}
		c.WaitingSince = &since
	}
	return c
}
