package review

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The queues' list and export plumbing, shared by applications and appeals.

// ExportLimit is the most rows an export returns.
const ExportLimit = 5000

// Countries is the country filter of a scope: nil for every country, else
// those it covers (none for a MARKET scope).
func Countries(s iam.Scope) []string {
	if s.IsGlobal() {
		return nil
	}
	if !s.IsCountryWide() {
		return []string{}
	}
	return append([]string{}, s.CountryIDs()...)
}

// Query is a queue's filters.
type Query struct {
	Status, CountryRef, Search, Queue string
	Page, PageSize                    int
}

// ParseQuery reads them; an unknown status or queue is a 400.
func ParseQuery(r *http.Request, statuses, queues []string) (Query, error) {
	v := r.URL.Query()
	q := Query{Status: v.Get("status"), CountryRef: v.Get("countrySlug"), Search: strings.TrimSpace(v.Get("search")), Queue: v.Get("queue"), Page: 1, PageSize: 20}
	var errs []httpx.FieldError
	if q.Status != "" && !slices.Contains(statuses, q.Status) {
		errs = append(errs, httpx.FieldError{Field: "status", Message: "unknown status"})
	}
	if q.Queue != "" && !slices.Contains(queues, q.Queue) {
		errs = append(errs, httpx.FieldError{Field: "queue", Message: "must be one of " + strings.Join(queues, ", ")})
	}
	if n, err := strconv.Atoi(v.Get("page")); err == nil && n >= 1 && n <= 100000 {
		q.Page = n
	}
	if n, err := strconv.Atoi(v.Get("pageSize")); err == nil && n >= 1 {
		q.PageSize = min(n, 100)
	}
	if len(errs) > 0 {
		return q, httpx.Validation(errs...)
	}
	return q, nil
}

// Country resolves the country filter inside the scope (404 when unknown or
// outside it, the same answer).
func (q Query) Country(ctx context.Context, db *sqlc.Queries, scope []string) (pgtype.Text, error) {
	if q.CountryRef == "" {
		return pgtype.Text{}, nil
	}
	id, err := db.CountryIDByRefInScope(ctx, sqlc.CountryIDByRefInScopeParams{Ref: q.CountryRef, CountryIds: scope})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.Text{}, httpx.NewError(404, "COUNTRY_NOT_FOUND", "Country not found")
	}
	return store.Text(id), err
}

// Limits are the page's LIMIT and OFFSET.
func (q Query) Limits() (limit, offset int32) {
	return int32(q.PageSize), int32((q.Page - 1) * q.PageSize) //nolint:gosec // both bounded by ParseQuery
}

// Paged is the list envelope the ERP reads.
func (q Query) Paged(name string, rows any, total int32) map[string]any {
	return map[string]any{name: rows, "total": total, "page": q.Page, "pageSize": q.PageSize, "totalPages": (int(total) + q.PageSize - 1) / q.PageSize}
}

func csvCell(s string) string {
	// A leading formula character is quoted as text: a spreadsheet must not run an applicant's input.
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		s = "'" + s
	}
	if strings.ContainsAny(s, "\",\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// WriteCSV sends an export.
func WriteCSV(w http.ResponseWriter, name string, now time.Time, header []string, rows [][]string) error {
	var b strings.Builder
	b.WriteString(strings.Join(header, ","))
	for _, r := range rows {
		cells := make([]string, len(r))
		for i, c := range r {
			cells[i] = csvCell(c)
		}
		b.WriteString("\r\n" + strings.Join(cells, ","))
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+"-"+now.UTC().Format("2006-01-02")+`.csv"`)
	w.WriteHeader(http.StatusOK)
	_, err := w.Write([]byte(b.String()))
	return err
}

// Day is a CSV date, "" for none.
func Day(t pgtype.Timestamp) string {
	if !t.Valid {
		return ""
	}
	return t.Time.UTC().Format("2006-01-02")
}

// NamesOf resolves admin names for a list: id → name, nil when unknown.
func NamesOf(ctx context.Context, admins Admins, ids ...pgtype.Text) (func(pgtype.Text) *string, error) {
	set := map[string]bool{}
	for _, id := range ids {
		set[id.String] = true
	}
	return adminNames(ctx, admins, set)
}
