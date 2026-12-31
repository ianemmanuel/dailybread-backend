// Package profile is a customer's own account as they read and correct it:
// GET and PATCH /api/customer/v1/me.
package profile

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// ActionUpdated is the audit action of a customer correcting their own account.
const ActionUpdated = "customer_account.profile_updated"

// longestName is of each of the two names, in characters.
const longestName = 60

var (
	errNothing = httpx.NewError(http.StatusBadRequest, "NO_CHANGES", "Nothing to update.")
	errVersion = httpx.NewError(http.StatusBadRequest, "MISSING_FIELDS", "expectedUpdatedAt is required: the version you were looking at.")
	errChanged = httpx.NewError(http.StatusConflict, "PROFILE_CHANGED", "Your details changed since you opened this page. Reload and try again.")
)

// Handlers serve the Customer App.
type Handlers struct{ Store *store.Store }

// Get: GET /api/customer/v1/me.
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	a, _ := iam.ActorFrom(r.Context())
	return h.answer(w, r, a.ID)
}

func (h *Handlers) answer(w http.ResponseWriter, r *http.Request, id string) error {
	p, err := h.Store.Q.CustomerProfile(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.OK(w, session.Present(p))
}

// field is one that may be sent: absent leaves it alone, null or "" clears it.
type field struct {
	sent  bool
	value string
}

// UnmarshalJSON implements json.Unmarshaler.
func (f *field) UnmarshalJSON(b []byte) error {
	f.sent = true
	if string(b) == "null" {
		return nil
	}
	if err := json.Unmarshal(b, &f.value); err != nil {
		return err
	}
	f.value = strings.TrimSpace(f.value)
	return nil
}

type change struct {
	FirstName         field       `json:"firstName"`
	LastName          field       `json:"lastName"`
	Phone             field       `json:"phone"`
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
}

// Update: PATCH /api/customer/v1/me {firstName?, lastName?, phone?, expectedUpdatedAt}.
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	me, _ := iam.ActorFrom(ctx)
	var in change
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if !in.FirstName.sent && !in.LastName.sent && !in.Phone.sent {
		return errNothing
	}
	if in.ExpectedUpdatedAt == nil {
		return errVersion
	}
	err := h.Store.Write(ctx, func(t store.Tx) error {
		a, err := t.LockAccount(ctx, me.ID)
		if err != nil {
			return err
		}
		// Suspended or deleted since the request was let in: no longer theirs to edit.
		if a.Status != sqlc.ConsumerStatusACTIVE || httpx.Time(a.UpdatedAt.Time).String() != in.ExpectedUpdatedAt.String() {
			return errChanged
		}
		var problems []httpx.FieldError
		changed := []string{}
		set := func(name string, f field, into *pgtype.Text, check func(string) (string, string)) {
			if !f.sent || f.value == into.String {
				return // what is already there stays, however it was written
			}
			v, problem := f.value, ""
			if v != "" {
				v, problem = check(v)
			}
			if problem != "" {
				problems = append(problems, httpx.FieldError{Field: name, Message: problem})
				return
			}
			if v != into.String {
				*into = store.Text(v)
				changed = append(changed, name)
			}
		}
		set("firstName", in.FirstName, &a.FirstName, nameOf)
		set("lastName", in.LastName, &a.LastName, nameOf)
		set("phone", in.Phone, &a.Phone, PhoneOf)
		if len(problems) > 0 {
			return httpx.Validation(problems...)
		}
		if len(changed) == 0 {
			return nil
		}
		if err = t.UpdateProfile(ctx, sqlc.UpdateProfileParams{ID: a.ID, FirstName: a.FirstName, LastName: a.LastName, Phone: a.Phone}); err != nil {
			return err
		}
		// Which fields, never what they said.
		return t.Record(ctx, store.Audit{Action: ActionUpdated, About: a.ID, CustomerID: a.ID, Changes: map[string]any{"fields": changed}})
	})
	if err != nil {
		return err
	}
	return h.answer(w, r, me.ID)
}

func nameOf(s string) (name, problem string) {
	switch {
	case utf8.RuneCountInString(s) > longestName:
		return "", "must be 60 characters or fewer"
	case strings.ContainsFunc(s, unicode.IsControl):
		return "", "has characters that cannot be used"
	case !strings.ContainsFunc(s, unicode.IsLetter):
		return "", "must have a letter in it"
	}
	return s, ""
}

var (
	international = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)
	separators    = strings.NewReplacer(" ", "", "\u00a0", "", "-", "", "(", "", ")", "", ".", "")
)

// PhoneOf is a phone number as it is kept: with its country code (E.164), without
// the spaces and dashes it was typed with. No country is ever assumed.
func PhoneOf(s string) (phone, problem string) {
	v := separators.Replace(s)
	if !international.MatchString(v) {
		return "", "must start with + and the country code, such as +254 700 000 000"
	}
	return v, ""
}
