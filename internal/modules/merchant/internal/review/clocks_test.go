package review

import (
	"testing"
	"time"
)

func TestClocks(t *testing.T) {
	t0 := time.Date(2027, 1, 4, 8, 0, 0, 0, time.UTC)
	h := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Hour) }
	p := func(n int) *time.Time { v := h(n); return &v }
	for _, c := range []struct {
		name           string
		spans          []Span
		closed         *time.Time
		now            int
		q, r, a, total int64 // hours
		on             string
	}{
		{"never submitted", nil, nil, 5, 0, 0, 0, 0, WaitingNobody},
		{"in the queue", []Span{{SubmittedAt: h(0)}}, nil, 3, 3, 0, 0, 3, WaitingReviewer},
		{"being reviewed", []Span{{SubmittedAt: h(0), PickedUpAt: p(2)}}, nil, 5, 2, 3, 0, 5, WaitingReviewer},
		{"sent back", []Span{{SubmittedAt: h(0), PickedUpAt: p(1), DecidedAt: p(4)}}, nil, 10, 1, 3, 6, 10, WaitingApplicant},
		{"resubmitted to the same reviewer", []Span{{SubmittedAt: h(0), PickedUpAt: p(1), DecidedAt: p(4)}, {SubmittedAt: h(10), PickedUpAt: p(1)}}, nil, 12, 1, 5, 6, 12, WaitingReviewer},
		{"approved", []Span{{SubmittedAt: h(0), PickedUpAt: p(1), DecidedAt: p(4)}}, p(4), 100, 1, 3, 0, 4, WaitingNobody},
		{"withdrawn unclaimed", []Span{{SubmittedAt: h(0)}}, p(6), 100, 6, 0, 0, 6, WaitingNobody},
	} {
		got := Measure(c.spans, c.closed, h(c.now))
		if got.QueueSeconds != c.q*3600 || got.ReviewSeconds != c.r*3600 || got.ApplicantSeconds != c.a*3600 || got.TotalSeconds != c.total*3600 || got.WaitingOn != c.on {
			t.Errorf("%s: %+v", c.name, got)
		}
		if (got.WaitingSince == nil) != (c.on == WaitingNobody) {
			t.Errorf("%s: waitingSince %v", c.name, got.WaitingSince)
		}
	}
}
