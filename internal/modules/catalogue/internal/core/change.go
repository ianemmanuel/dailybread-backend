package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/moderation"
)

// Change is one write to a merchant's catalogue, under that merchant's lock.
type Change struct {
	*store.Tx
	MerchantID string
	By         store.Actor
	Now        time.Time
	// Scheduled is the scheduled change this is, if it is one: its audit says so.
	Scheduled string
}

// ErrPreview ends a change that was only asked about: nothing of it is kept.
var ErrPreview = errors.New("catalogue: only a preview")

// Author runs a member's change to the merchant's catalogue.
func (e *Env) Author(ctx context.Context, m Member, fn func(c *Change) error) error {
	return e.Change(ctx, m.MerchantID, store.MerchantUser(m.UserID), fn)
}

// Change runs fn in one transaction, holding the merchant's lock.
func (e *Env) Change(ctx context.Context, merchantID string, by store.Actor, fn func(c *Change) error) error {
	return e.Store.Write(ctx, func(tx *store.Tx) error {
		if err := tx.Q.LockMerchant(ctx, merchantID); err != nil {
			return err
		}
		return fn(&Change{Tx: tx, MerchantID: merchantID, By: by, Now: e.Now()})
	})
}

// Log is the AuditLog row of one entity this change made or altered.
func (c *Change) Log(ctx context.Context, action, entity, id string, changes, metadata any) error {
	if c.Scheduled != "" {
		m := map[string]any{"scheduledChangeId": c.Scheduled}
		if more, ok := metadata.(map[string]any); ok {
			maps.Copy(m, more)
		}
		metadata = m
	}
	return c.Audit(ctx, c.By, action, entity, id, changes, metadata, c.Now)
}

// Diff is the fields that differ, before and after; nil when none does.
func Diff(before, after map[string]any) any {
	b, a := map[string]any{}, map[string]any{}
	for k, v := range after {
		if !reflect.DeepEqual(before[k], v) {
			b[k], a[k] = before[k], v
		}
	}
	if len(a) == 0 {
		return nil
	}
	return map[string]any{"before": b, "after": a}
}

// Screen is why a text is held: each field is named by the flag it raises.
func Screen(fields ...moderation.Field) []string {
	flags := []string{}
	for _, f := range moderation.ScreenText(fields...) {
		if !slices.Contains(flags, f.Field) {
			flags = append(flags, f.Field)
		}
	}
	return flags
}

// Held is the review of text that was just screened: flagged, or cleared.
func Held(flags []string, now time.Time) (status sqlc.ProfileReviewStatus, flaggedAt *time.Time) {
	if len(flags) > 0 {
		return rules.Flagged, &now
	}
	return rules.AutoApproved, nil
}

// Recheck re-derives the review of items after something about their groups
// changed. rescreened: the merchant changed a group's words.
func (c *Change) Recheck(ctx context.Context, itemIDs []string, rescreened bool) error {
	items, err := Load(ctx, c.Q, itemIDs)
	if err != nil {
		return err
	}
	for _, i := range items {
		blocked := slices.ContainsFunc(i.Groups, func(g Group) bool { return !rules.Visible(string(g.Row.ReviewStatus)) })
		was := rules.Review{Status: string(i.Row.ReviewStatus), Flags: i.Row.FlagReasons, SentBack: i.Row.RejectionReason.Valid}
		next, moved := rules.NextReview(was, rules.GroupChange{Blocked: blocked, Rescreened: rescreened})
		if !moved {
			continue
		}
		p := sqlc.SetItemReviewParams{ID: i.Row.ID, ReviewStatus: sqlc.ProfileReviewStatus(next.Status), FlagReasons: next.Flags,
			FlaggedAt: i.Row.FlaggedAt, RejectionReason: i.Row.RejectionReason, Now: store.TS(c.Now)}
		switch {
		case next.Status == rules.AutoApproved || i.Row.Status == rules.Draft: // a draft is in no queue yet
			p.FlaggedAt = store.TSPtr(nil)
		case next.Status == rules.Flagged && was.Status != rules.Flagged:
			p.FlaggedAt = store.TS(c.Now)
		}
		if err := c.Q.SetItemReview(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// CombosHold checks the combos on the menu that an item is a part of, after its
// choices changed: they keep their prices there.
func (c *Change) CombosHold(ctx context.Context, itemID string) error {
	combos, err := c.Q.CombosWith(ctx, []string{itemID})
	if err != nil || len(combos) == 0 {
		return err
	}
	ids := make([]string, len(combos))
	for n, x := range combos {
		ids[n] = x.ID
	}
	found, err := Load(ctx, c.Q, ids)
	if err != nil {
		return err
	}
	for _, x := range found {
		if x.Row.Status != rules.Active {
			continue
		}
		if err := x.Check(); err != nil {
			return err
		}
	}
	return nil
}

// ─── A change to something shared ────────────────────────────────────────────

// Impact is what a change to a group or an add-on does to the items using it.
type Impact struct {
	// ImpactKey confirms exactly this change with exactly this effect.
	ImpactKey string `json:"impactKey"`
	// ConfirmationRequired: more than one item is affected, so the save needs the key.
	ConfirmationRequired bool         `json:"confirmationRequired"`
	Items                []ItemImpact `json:"items"`
	Prices               []PriceMove  `json:"prices"`
	// Blocked: at least one item on the menu would become invalid.
	Blocked bool `json:"blocked"`
}

// ItemImpact is one affected item.
type ItemImpact struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	// Outlets that offer it, each with its list price.
	Outlets []OutletPrice `json:"outlets"`
	// The least a customer could pay for it, before and after.
	LowestBeforeMinor int      `json:"lowestBeforeMinor"`
	LowestAfterMinor  int      `json:"lowestAfterMinor"`
	Problem           *Problem `json:"problem"`
}

// OutletPrice is what an item is listed at, at one outlet.
type OutletPrice struct {
	OutletID   string `json:"outletId"`
	PriceMinor int    `json:"priceMinor"`
	// Missing are the compulsory choices the outlet would have too little of,
	// given what it is out of now: nobody could order the item there until it has.
	Missing []string `json:"missing"`
}

// Problem is a rule an item would break. It stops the save only for an item on
// the menu: the others are checked when they are put there.
type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// PriceMove is a choice whose price changes; nil is a choice that is not there.
type PriceMove struct {
	Group       string `json:"group"`
	Choice      string `json:"choice"`
	BeforeMinor *int   `json:"beforeMinor"`
	AfterMinor  *int   `json:"afterMinor"`
}

var (
	errConfirm = httpx.NewError(http.StatusConflict, "IMPACT_CONFIRMATION_REQUIRED", "This is used by more than one item. Look at what it changes, then confirm.")
	errImpact  = httpx.NewError(http.StatusConflict, "IMPACT_CHANGED", "What this change affects is no longer what you confirmed. Look at it again.")
)

// Shared is a change to something items share.
type Shared struct {
	// What names the change (kind, id and verb) and Body is what was asked: both are
	// in the key, so one confirmation never saves another change.
	What    string
	Body    any
	Key     string
	Preview bool
	// ItemIDs are the live items it reaches.
	ItemIDs []string
	Apply   func() error
}

// Shared applies a change to something shared, checks every item it reaches,
// and has the merchant confirm it when that is more than one. A preview runs the
// very same steps and then gives everything up with ErrPreview, so the two
// cannot disagree.
func (c *Change) Shared(ctx context.Context, s Shared) (Impact, error) {
	// A combo made of one of the items is reached too: they keep their choices in it.
	combos, err := c.Q.CombosWith(ctx, s.ItemIDs)
	if err != nil {
		return Impact{}, err
	}
	ids := slices.Clone(s.ItemIDs)
	for _, x := range combos {
		ids = append(ids, x.ID)
	}
	before, err := Load(ctx, c.Q, ids)
	if err != nil {
		return Impact{}, err
	}
	if err := s.Apply(); err != nil {
		return Impact{}, err
	}
	after, err := Load(ctx, c.Q, ids)
	if err != nil {
		return Impact{}, err
	}
	out, broken := compare(before, after, c.Now)
	b, err := json.Marshal([]any{s.What, s.Body, out})
	if err != nil {
		return Impact{}, err
	}
	sum := sha256.Sum256(b)
	out.ImpactKey = hex.EncodeToString(sum[:16])
	switch {
	case s.Preview:
		return out, ErrPreview
	case broken != nil:
		return out, broken
	case out.ConfirmationRequired && s.Key == "":
		return out, errConfirm
	case out.ConfirmationRequired && s.Key != out.ImpactKey:
		return out, errImpact
	}
	return out, nil
}

func compare(before, after []Item, now time.Time) (Impact, error) {
	out := Impact{ConfirmationRequired: len(after) > 1, Items: []ItemImpact{}, Prices: []PriceMove{}}
	was := map[string]Item{}
	for _, i := range before {
		was[i.Row.ID] = i
	}
	var broken error
	seen := map[string]bool{}
	for _, i := range after {
		x := ItemImpact{ID: i.Row.ID, Name: i.Row.Name, Status: string(i.Row.Status), Outlets: []OutletPrice{},
			LowestBeforeMinor: was[i.Row.ID].Lowest(), LowestAfterMinor: i.Lowest()}
		for _, o := range i.Offerings {
			x.Outlets = append(x.Outlets, OutletPrice{o.OutletId, RuleOf(o).List(int(i.Row.BasePriceMinor)), i.Missing(o.OutletId, now)})
		}
		if err := i.Check(); err != nil {
			var e *httpx.Error
			if !errors.As(err, &e) {
				return out, err
			}
			x.Problem = &Problem{e.Code, e.Message}
			if i.Row.Status == rules.Active {
				out.Blocked = true
				if broken == nil {
					broken = err
				}
			}
		}
		out.Items = append(out.Items, x)
		for _, g := range i.Groups {
			if seen[g.Row.ID] {
				continue
			}
			seen[g.Row.ID] = true
			for _, old := range was[i.Row.ID].Groups {
				if old.Row.ID == g.Row.ID {
					out.Prices = append(out.Prices, moves(old, g)...)
				}
			}
		}
	}
	return out, broken
}

// moves are the choices of a group whose price is not what it was.
func moves(before, after Group) []PriceMove {
	old, out := map[string]int{}, []PriceMove{}
	for _, c := range before.Choices {
		if !c.AddOnArchived {
			old[c.ID] = int(c.PriceMinor)
		}
	}
	for _, c := range after.Choices {
		if c.AddOnArchived {
			continue
		}
		now := int(c.PriceMinor)
		if p, ok := old[c.ID]; !ok {
			out = append(out, PriceMove{after.Row.Name, c.Name, nil, &now})
		} else if delete(old, c.ID); p != now {
			out = append(out, PriceMove{after.Row.Name, c.Name, &p, &now})
		}
	}
	for _, c := range before.Choices {
		if p, gone := old[c.ID]; gone {
			out = append(out, PriceMove{after.Row.Name, c.Name, &p, nil})
		}
	}
	return out
}
