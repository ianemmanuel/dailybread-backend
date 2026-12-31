// Package names tells apart, once, the first and last names of customers whose
// name was kept as one string (cmd/customernames). It never cuts a name up: it
// takes a pair Clerk gave for that customer, and only one that reads exactly as the
// name that was kept. Every other customer completes their own.
package names

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// ActionSplit is the audit action, a system one.
const ActionSplit = "customer_account.names_imported"

// Source is the names Clerk has and had for a customer, and whether Clerk could be
// asked now (iam.Module.CustomerNamesFromClerk).
type Source func(ctx context.Context, externalAuthID string, confirm bool) (names []iam.ClerkName, asked bool, err error)

// Result is what a run found. Without apply nothing is written.
type Result struct {
	Accounts int
	// Split were given the two names; Already had them; Incomplete are for the
	// customer to complete; Unasked could not be asked about at Clerk: run it again.
	Split, Already, Incomplete, Unasked int
}

// Import runs over every account that is not deleted. Running it again changes
// nothing that was changed, and never a name somebody has given.
func Import(ctx context.Context, s *store.Store, from Source, apply bool) (Result, error) {
	var out Result
	for after := ""; ; {
		rows, err := s.Q.NamesToSplit(ctx, after)
		if err != nil || len(rows) == 0 {
			return out, err
		}
		for _, a := range rows {
			after = a.ID
			out.Accounts++
			found, asked, err := from(ctx, a.ExternalAuthId, apply)
			if err != nil {
				return out, err
			}
			if !asked {
				out.Unasked++
			}
			first, last, ok := Match(a.FullName, found)
			switch {
			case !a.Empty:
				out.Already++
			case !ok:
				out.Incomplete++
			default:
				out.Split++
				if apply {
					if err = split(ctx, s, a, first, last); err != nil {
						return out, err
					}
				}
			}
		}
	}
}

func split(ctx context.Context, s *store.Store, a sqlc.NamesToSplitRow, first, last string) error {
	return s.Write(ctx, func(t store.Tx) error {
		n, err := t.SplitName(ctx, sqlc.SplitNameParams{ID: a.ID, FirstName: store.Text(first), LastName: store.Text(last), FullName: store.Text(a.FullName)})
		if err != nil || n == 0 { // given or changed meanwhile
			return err
		}
		return t.Record(ctx, store.Audit{Action: ActionSplit, About: a.ID, Changes: map[string]any{"fields": []string{"firstName", "lastName"}}})
	})
}

// Match is the pair that reads exactly as full. Two different pairs that both do
// ("Mary Ann" + "Lee", "Mary" + "Ann Lee") say nothing.
func Match(full string, found []iam.ClerkName) (first, last string, ok bool) {
	for _, n := range found {
		joined := n.First + " " + n.Last
		if n.First == "" || n.Last == "" {
			joined = n.First + n.Last
		}
		if full == "" || joined != full {
			continue
		}
		if ok && (n.First != first || n.Last != last) {
			return "", "", false
		}
		first, last, ok = n.First, n.Last, true
	}
	return first, last, ok
}
