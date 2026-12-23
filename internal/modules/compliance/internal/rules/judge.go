package rules

import (
	"time"
	_ "time/tzdata" // the jurisdictions' zones, wherever the process runs
)

// Where one requirement stands.
const (
	Missing       = "MISSING"
	PendingReview = "PENDING_REVIEW"
	Approved      = "APPROVED"
	Expired       = "EXPIRED"
	Rejected      = "REJECTED"
	Invalidated   = "INVALIDATED"
	// ExpiryMissing: there is a document, without the expiry date its
	// requirement asks for. It answers nothing: how long it holds is unknown.
	ExpiryMissing = "EXPIRY_MISSING"
)

// Issues a requirement raises (ComplianceIssueKind).
const (
	IssueMissing     = "MISSING"
	IssueExpired     = "EXPIRED"
	IssueExpiring    = "EXPIRING_SOON"
	IssueInvalidated = "INVALIDATED"
)

// Two protections keep our own review time from being held against a merchant.
// Neither covers what the law requires, and neither runs from an upload, so
// submitting again cannot extend one.
const (
	// MaxProtectionDays bounds the protection of a renewal (architecture §5.4):
	// from the old document's expiry, for a replacement submitted before it.
	MaxProtectionDays = 30
	// MaxReviewDays bounds the protection of a submission for which nothing
	// valid was in force: from its deadline, when it was submitted before that.
	MaxReviewDays = 30
	// EscalateReviewDays before a protection ends, the review is escalated.
	EscalateReviewDays = 7
)

// Doc is one document of a subject.
type Doc struct {
	ID          string
	Status      string // the DocumentStatus enum
	Expiry      *time.Time
	SubmittedAt time.Time
	// InvalidatedAt is set for an INVALIDATED document.
	InvalidatedAt *time.Time
	// LastReminder is the tightest reminder already sent (days before expiry).
	LastReminder *int
}

// Input is what one requirement is judged from.
type Input struct {
	Requirement Requirement
	// Current is the document in force (or that was), Pending the one waiting
	// for review or sent back. Either may be nil.
	Current, Pending *Doc
	// WaivedUntil is an active waiver's end; nil: none.
	WaivedUntil *time.Time
	// SubjectSince is when the merchant or outlet came to be, by the approval of
	// its application: nothing applied to it before.
	SubjectSince time.Time
	// Asked and AskedExpiry: that application was already judged by this
	// requirement, and by its expiry date. It is then no news to the merchant,
	// and approval starts no grace period for it.
	Asked, AskedExpiry bool
	// Zone is the jurisdiction's: an expiry date is a local calendar date.
	Zone *time.Location
}

// Item is one requirement judged at an instant.
type Item struct {
	Requirement Requirement
	Standing    string
	// Issue is the compliance issue it raises, "" when there is none.
	Issue string
	// Expiry is the stated date of the document in force.
	Expiry   *time.Time
	DaysLeft *int
	// ReplacementPending: a new document waits for review.
	ReplacementPending bool
	// ConsequenceAt is when the action applies (or applied); nil: it does not.
	ConsequenceAt *time.Time
	// InGrace and Protected: the consequence is still held off, by the grace
	// period or by the review of a replacement submitted in time.
	InGrace, Protected bool
	// ReviewBy is when the protection of the submission waiting for review
	// ends; nil: none applies. ReviewDue: that is near, or past.
	ReviewBy  *time.Time
	ReviewDue bool
	Waived    bool
	// Enforced: the requirement's action applies now.
	Enforced bool
	// NextChange is when this judgement can change by time alone.
	NextChange *time.Time
}

// Gates reports whether the item stops the subject from taking orders now.
func (i Item) Gates() bool { return i.Enforced && i.Requirement.Action != Warn }

// EndOfExpiry is the instant a document stops being valid: the end of the
// stated day in the jurisdiction. Expiry dates are stored as that day's UTC
// midnight.
func EndOfExpiry(expiry time.Time, zone *time.Location) time.Time {
	y, m, d := expiry.UTC().Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, zone)
}

// DaysUntil counts the local calendar days from today to the stated day: 0 on
// the day itself, negative after it.
func DaysUntil(expiry, now time.Time, zone *time.Location) int {
	ey, em, ed := expiry.UTC().Date()
	ny, nm, nd := now.In(zone).Date()
	return int(time.Date(ey, em, ed, 0, 0, 0, 0, time.UTC).Sub(time.Date(ny, nm, nd, 0, 0, 0, 0, time.UTC)).Hours() / 24)
}

// AddDays adds calendar days in the zone (a day is not always 24 hours).
func AddDays(t time.Time, days int, zone *time.Location) time.Time {
	return t.In(zone).AddDate(0, 0, days)
}

// Standing is where one document stands by itself.
func Standing(d *Doc, now time.Time, zone *time.Location) string {
	switch {
	case d == nil:
		return Missing
	case d.Status == "REJECTED":
		return Rejected
	case d.Status == "INVALIDATED":
		return Invalidated
	case d.Status == "EXPIRED" || d.Expiry != nil && !now.Before(EndOfExpiry(*d.Expiry, zone)):
		return Expired
	case d.Status == "PENDING":
		return PendingReview
	case d.Status == "APPROVED":
		return Approved
	}
	return Missing
}

// StandingFor is where a document stands against its requirement: one without
// the expiry date asked for is neither verified nor ready for review.
func StandingFor(r Requirement, d *Doc, now time.Time, zone *time.Location) string {
	st := Standing(d, now, zone)
	if (st == Approved || st == PendingReview) && r.RequiresExpiry && d.Expiry == nil {
		return ExpiryMissing
	}
	return st
}

// complete reports whether a document waits for our review with nothing left
// for the merchant to do.
func complete(r Requirement, d *Doc, now time.Time, zone *time.Location) bool {
	return d != nil && StandingFor(r, d, now, zone) == PendingReview
}

// Judge is the enforcement rule (architecture §5.4), for one requirement:
//
//   - a verified document holds to the end of its stated day; a replacement
//     under review changes nothing about it;
//   - one verified without the expiry date its requirement asks for does not
//     hold: it is as good as missing, since that date was asked for;
//   - an expired one leads to the action after the grace period, or once the
//     review of a replacement submitted before the expiry has had its time
//     (at most MaxProtectionDays after the expiry; not for what the law
//     requires), whichever is later;
//   - an invalidated one leads to it at once: neither grace nor protection
//     covers a document known not to be good;
//   - a document that never was there leads to it after the grace period, which
//     runs from when the requirement first applied to this merchant or outlet:
//     its introduction, or the approval that brought the subject into being.
//     One its application was already judged by gets no grace from approval;
//   - one submitted complete before that deadline holds the action off while we
//     review it, at most MaxReviewDays after the deadline. It is still not
//     verified;
//   - what the law requires has no grace and no protection;
//   - a waiver holds the action off while it lasts, and never for what the law
//     requires. The issue stays an issue.
func Judge(in Input, now time.Time) Item {
	zone := in.Zone
	if zone == nil {
		zone = time.UTC
	}
	r := in.Requirement
	if r.LegallyMandatory {
		r.GraceDays = 0 // whatever was stored
	}
	it := Item{Requirement: r, Standing: StandingFor(r, in.Current, now, zone)}
	pending := in.Pending != nil && in.Pending.Status == "PENDING"
	ready := complete(r, in.Pending, now, zone)
	it.ReplacementPending = pending && in.Current != nil
	next := func(t time.Time) {
		if t.After(now) && (it.NextChange == nil || t.Before(*it.NextChange)) {
			it.NextChange = &t
		}
	}
	// consequence sets when the action applies: at, or later for a submission
	// that beat its deadline and waits for us, days after that deadline at most.
	consequence := func(at, deadline time.Time, days int) {
		if ready && !r.LegallyMandatory && in.Pending.SubmittedAt.Before(deadline) {
			if p := AddDays(deadline, days, zone); p.After(at) {
				it.Protected = !now.Before(at) && now.Before(p)
				due := AddDays(p, -EscalateReviewDays, zone)
				it.ReviewBy, it.ReviewDue = &p, !now.Before(due)
				next(at)
				next(due)
				if in.Pending.Expiry != nil {
					next(EndOfExpiry(*in.Pending.Expiry, zone)) // then it is no answer any more
				}
				at = p
			}
		}
		it.ConsequenceAt, it.InGrace = &at, now.Before(at) && !it.Protected
	}
	// absent: nothing valid is there, and the demand dates from introduced.
	absent := func(introduced time.Time, asked bool) {
		since, grace := in.SubjectSince, r.GraceDays
		if introduced.After(since) {
			since = introduced
		} else if asked {
			grace = 0
		}
		at := AddDays(since, grace, zone)
		consequence(at, at, MaxReviewDays)
	}

	if in.Current != nil && in.Current.Expiry != nil {
		it.Expiry = in.Current.Expiry
		d := DaysUntil(*it.Expiry, now, zone)
		it.DaysLeft = &d
	}
	switch it.Standing {
	case ExpiryMissing:
		it.Issue = IssueMissing
		absent(r.ExpirySince, in.AskedExpiry)
	case Approved:
		if it.Expiry != nil {
			end := EndOfExpiry(*it.Expiry, zone)
			next(end)
			if *it.DaysLeft <= r.WarningDays {
				it.Issue = IssueExpiring
			} else {
				next(AddDays(end, -r.WarningDays-1, zone))
			}
		}
	case Expired:
		it.Issue = IssueExpired
		end := now
		if it.Expiry != nil {
			end = EndOfExpiry(*it.Expiry, zone)
		}
		consequence(AddDays(end, r.GraceDays, zone), end, MaxProtectionDays)
	case Invalidated:
		it.Issue = IssueInvalidated
		at := now
		if in.Current.InvalidatedAt != nil {
			at = *in.Current.InvalidatedAt
		}
		it.ConsequenceAt = &at
	default: // nothing was ever verified
		absent(r.IntroducedAt, in.Asked)
		switch {
		case pending && !ready:
			it.Standing, it.Issue = StandingFor(r, in.Pending, now, zone), IssueMissing
		case pending:
			it.Standing = PendingReview
		case in.Pending != nil:
			it.Standing, it.Issue = Rejected, IssueMissing
		default:
			it.Issue = IssueMissing
		}
	}
	if !r.Required {
		// An optional document is shown where it stands, and nothing follows.
		it.Issue, it.ConsequenceAt, it.InGrace, it.Protected, it.ReviewBy, it.ReviewDue = "", nil, false, false, nil, false
		return it
	}
	if it.ConsequenceAt != nil {
		next(*it.ConsequenceAt)
		it.Enforced = !now.Before(*it.ConsequenceAt)
	}
	if in.WaivedUntil != nil && now.Before(*in.WaivedUntil) && !r.LegallyMandatory && it.Issue != IssueExpiring && it.ConsequenceAt != nil {
		it.Waived, it.Enforced = true, false
		next(*in.WaivedUntil)
	}
	return it
}

// Reminders are the days before (and on) the expiry a merchant is reminded.
var Reminders = []int{60, 30, 14, 7, 3, 1, 0}

// ReminderDue is the reminder a document is due now: the tightest one reached
// that has not been sent. A document found late gets one reminder, not one per
// step it missed.
func ReminderDue(d Doc, now time.Time, zone *time.Location) (days int, due bool) {
	if d.Status != "APPROVED" || d.Expiry == nil {
		return 0, false
	}
	left := DaysUntil(*d.Expiry, now, zone)
	if left < 0 {
		return 0, false
	}
	step, found := 0, false
	for _, s := range Reminders { // from the widest: the last one still covering it is the tightest
		if left <= s {
			step, found = s, true
		}
	}
	if !found || (d.LastReminder != nil && *d.LastReminder <= step) {
		return 0, false
	}
	return step, true
}
