// Package profiles is the outlet's profile overrides (merchant PLAN 1.9;
// architecture §3). The merchant's profile is the brand; an outlet overrides
// it explicitly, field by field: a missing override inherits the merchant's
// value, and the lists (business categories, cuisines) take additions and
// exclusions rather than assuming every merchant value applies to every
// outlet.
package profiles

import "slices"

// Override modes of a category or cuisine.
const (
	ModeAdd     = "ADD"
	ModeExclude = "EXCLUDE"
)

// Fields are the profile values an outlet may override.
type Fields struct {
	DisplayName *string `json:"displayName"`
	Tagline     *string `json:"tagline"`
	Description *string `json:"description"`
	PublicEmail *string `json:"publicEmail"`
	PublicPhone *string `json:"publicPhone"`
	LogoKey     *string `json:"logoStorageKey"`
	CoverKey    *string `json:"coverStorageKey"`
}

// Choice is a list override: add an item the merchant lacks, or exclude one
// it has.
type Choice struct {
	ID   string `json:"id"`
	Mode string `json:"mode"`
}

// Merchant is what an outlet inherits.
type Merchant struct {
	Fields
	CategoryIDs []string
	CuisineIDs  []string
}

// Override is an outlet's own say. A nil field inherits.
type Override struct {
	Fields
	Categories []Choice
	Cuisines   []Choice
}

// Effective is what the outlet presents: the merchant's values with the
// outlet's overrides applied.
type Effective struct {
	Fields
	CategoryIDs []string
	CuisineIDs  []string
}

func pick(override, inherited *string) *string {
	if override != nil {
		return override
	}
	return inherited
}

// apply is the merchant's list, plus the additions, minus the exclusions,
// sorted and without duplicates. An addition the merchant already has and an
// exclusion it lacks change nothing (so a merchant edit never invalidates an
// outlet's overrides).
func apply(inherited []string, choices []Choice) []string {
	set := map[string]bool{}
	for _, id := range inherited {
		set[id] = true
	}
	for _, c := range choices {
		switch c.Mode {
		case ModeAdd:
			set[c.ID] = true
		case ModeExclude:
			delete(set, c.ID)
		}
	}
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// Resolve is the inheritance rule, pure: no database, no clock.
func Resolve(m Merchant, o Override) Effective {
	return Effective{
		Fields: Fields{
			DisplayName: pick(o.DisplayName, m.DisplayName),
			Tagline:     pick(o.Tagline, m.Tagline),
			Description: pick(o.Description, m.Description),
			PublicEmail: pick(o.PublicEmail, m.PublicEmail),
			PublicPhone: pick(o.PublicPhone, m.PublicPhone),
			LogoKey:     pick(o.LogoKey, m.LogoKey),
			CoverKey:    pick(o.CoverKey, m.CoverKey),
		},
		CategoryIDs: apply(m.CategoryIDs, o.Categories),
		CuisineIDs:  apply(m.CuisineIDs, o.Cuisines),
	}
}

// PublicView is what a customer may be shown: the effective presentation
// only. It carries no override, no source and no internal field; a field
// added to the outlet profile is not public until it is added here.
type PublicView struct {
	DisplayName *string  `json:"displayName"`
	Tagline     *string  `json:"tagline"`
	Description *string  `json:"description"`
	PublicEmail *string  `json:"publicEmail"`
	PublicPhone *string  `json:"publicPhone"`
	LogoKey     *string  `json:"logoStorageKey"`
	CoverKey    *string  `json:"coverStorageKey"`
	CategoryIDs []string `json:"businessCategoryIds"`
	CuisineIDs  []string `json:"cuisineIds"`
}

// Public projects an effective profile for customers.
func Public(e Effective) PublicView {
	return PublicView{
		DisplayName: e.DisplayName, Tagline: e.Tagline, Description: e.Description, PublicEmail: e.PublicEmail,
		PublicPhone: e.PublicPhone, LogoKey: e.LogoKey, CoverKey: e.CoverKey,
		CategoryIDs: e.CategoryIDs, CuisineIDs: e.CuisineIDs,
	}
}

// Source says, per field, whether the value is the outlet's or inherited.
func Source(m Merchant, o Override) map[string]string {
	src := func(override *string) string {
		if override != nil {
			return "OUTLET"
		}
		return "MERCHANT"
	}
	return map[string]string{
		"displayName": src(o.DisplayName), "tagline": src(o.Tagline), "description": src(o.Description),
		"publicEmail": src(o.PublicEmail), "publicPhone": src(o.PublicPhone),
		"logoStorageKey": src(o.LogoKey), "coverStorageKey": src(o.CoverKey),
	}
}
