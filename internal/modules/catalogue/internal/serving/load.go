package serving

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// Schedules reads the schedules of menus. The answer finds one: a menu's own, or
// with an outlet the one that replaces it there.
func Schedules(ctx context.Context, q *sqlc.Queries, menuIDs []string) (func(menu, outlet string, alwaysOn bool) Schedule, error) {
	windows, err := q.WindowsOfMenus(ctx, menuIDs)
	if err != nil {
		return nil, err
	}
	dates, err := q.DatesOfMenus(ctx, menuIDs)
	if err != nil {
		return nil, err
	}
	type key struct{ menu, outlet string } // outlet "" is the menu's own
	at := map[key]*Schedule{}
	of := func(menu string, outlet pgtype.Text) *Schedule {
		k := key{menu, outlet.String}
		if at[k] == nil {
			at[k] = &Schedule{Windows: []Window{}, Dates: []Date{}}
		}
		return at[k]
	}
	for _, w := range windows {
		s := of(w.MenuId, w.OutletId)
		s.Windows = append(s.Windows, Window{w.DayOfWeek, Hours{w.OpenTime, w.CloseTime}})
	}
	for _, d := range dates {
		s := of(d.MenuId, d.OutletId)
		if n := len(s.Dates); n == 0 || s.Dates[n-1].Date != d.Day {
			s.Dates = append(s.Dates, Date{d.Day, []Hours{}})
		}
		if d.OpenTime.Valid {
			last := &s.Dates[len(s.Dates)-1]
			last.Hours = append(last.Hours, Hours{d.OpenTime.String, d.CloseTime.String})
		}
	}
	return func(menu, outlet string, alwaysOn bool) Schedule {
		out := *of(menu, pgtype.Text{String: outlet})
		out.AlwaysOn = alwaysOn
		return out
	}, nil
}

// Menu is a published menu as one outlet serves it.
type Menu struct {
	Row      sqlc.CatalogueMenu
	Schedule Schedule
	Items    map[string]bool
}

// Outlet is what the menus of an outlet say.
type Outlet struct {
	// Governed: it has published a menu once, so that only what is on a published
	// menu is on sale, while that menu is served. Otherwise everything always is.
	Governed bool
	Menus    []Menu // published, as the merchant orders them: by name
}

// Load reads the published menus of outlets. An outlet that never published one
// is absent.
func Load(ctx context.Context, q *sqlc.Queries, outletIDs []string) (map[string]Outlet, error) {
	out := map[string]Outlet{}
	governed, err := q.GovernedOutlets(ctx, outletIDs)
	if err != nil || len(governed) == 0 {
		return out, err
	}
	for _, id := range governed {
		out[id] = Outlet{Governed: true}
	}
	rows, err := q.PublishedMenusAt(ctx, governed)
	if err != nil || len(rows) == 0 {
		return out, err
	}
	ids := []string{}
	for _, r := range rows {
		if !slices.Contains(ids, r.CatalogueMenu.ID) {
			ids = append(ids, r.CatalogueMenu.ID)
		}
	}
	of, err := Schedules(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	links, err := q.ItemIDsOfMenus(ctx, ids)
	if err != nil {
		return nil, err
	}
	items := map[string]map[string]bool{}
	for _, l := range links {
		if items[l.MenuId] == nil {
			items[l.MenuId] = map[string]bool{}
		}
		items[l.MenuId][l.MenuItemId] = true
	}
	for _, r := range rows {
		m := Menu{Row: r.CatalogueMenu, Items: items[r.CatalogueMenu.ID], Schedule: of(r.CatalogueMenu.ID, "", r.CatalogueMenu.AlwaysOn)}
		if r.OwnAlwaysOn.Valid {
			m.Schedule = of(m.Row.ID, r.OutletId, r.OwnAlwaysOn.Bool)
		}
		o := out[r.OutletId]
		o.Menus = append(o.Menus, m)
		out[r.OutletId] = o
	}
	return out, nil
}

// Lists is whether the menus have an item at all, served now or not.
func (o Outlet) Lists(itemID string) bool {
	return !o.Governed || slices.ContainsFunc(o.Menus, func(m Menu) bool { return m.Items[itemID] })
}

// Clock reads the menus of an outlet at an instant.
type Clock struct {
	At  time.Time
	Loc *time.Location
	// Open is when the outlet itself is open: the next time something is served is
	// one at which it can be had. nil: nobody says. That the outlet is closed now is
	// its own answer, not the menu's.
	Open schedule.Hours
	// NowOnly leaves the next time out: for whoever weighs many outlets.
	NowOnly bool
}

// Menu is when the menu is served.
func (c Clock) Menu(m Menu) Serving { return c.read(m.Schedule) }

func (c Clock) read(s Schedule) Serving {
	all := []schedule.Hours{s.Calendar()}
	if span, on := all[0].At(c.At, c.Loc); on {
		if span.Close.IsZero() {
			return Always
		}
		return Serving{Now: true, Until: stamp(span.Close)}
	}
	if c.NowOnly {
		return Serving{}
	}
	if c.Open != nil {
		all = append(all, c.Open)
	}
	if next, ok := schedule.NextAll(all, c.At, c.Loc); ok {
		return Serving{NextAt: stamp(next)}
	}
	return Serving{}
}

// Served is when each item of the outlet is served. What no menu ever says is
// absent; without menus everything always is.
func (c Clock) Served(o Outlet) func(itemID string) Serving {
	if !o.Governed {
		return func(string) Serving { return Always }
	}
	by := map[string]Serving{}
	for _, m := range o.Menus {
		s := c.Menu(m)
		for id := range m.Items {
			if was, known := by[id]; known {
				by[id] = was.Either(s)
			} else {
				by[id] = s
			}
		}
	}
	return func(itemID string) Serving { return by[itemID] }
}
