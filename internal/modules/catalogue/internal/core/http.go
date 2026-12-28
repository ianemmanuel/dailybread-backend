package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Whole decodes a save that replaces everything: each of keys must be there, if
// only as null. A client that forgot a field would otherwise clear it.
func Whole(w http.ResponseWriter, r *http.Request, dst any, keys ...string) error {
	var raw json.RawMessage
	if err := httpx.Decode(w, r, &raw); err != nil {
		return err
	}
	var given map[string]json.RawMessage
	if len(raw) > 0 && json.Unmarshal(raw, &given) != nil {
		return httpx.NewError(http.StatusBadRequest, "INVALID_JSON", "Malformed JSON body.")
	}
	var missing []httpx.FieldError
	for _, k := range keys {
		if _, ok := given[k]; !ok {
			missing = append(missing, httpx.FieldError{Field: k, Message: "is required"})
		}
	}
	if len(missing) > 0 {
		e := httpx.NewError(http.StatusBadRequest, "MISSING_FIELDS", "Send every field of what you are saving.")
		e.Fields = missing
		return e
	}
	again := r.Clone(r.Context())
	again.Body = http.NoBody
	if len(raw) > 0 {
		again.Body = readCloser{bytes.NewReader(raw)}
	}
	return httpx.Decode(w, again, dst)
}

type readCloser struct{ *bytes.Reader }

func (readCloser) Close() error { return nil }

// ErrSame ends a save that changed nothing: no version, and no audit row.
var ErrSame = errors.New("catalogue: nothing changed")

// Done turns the two ways a change ends without being kept into success.
func Done(err error) error {
	if errors.Is(err, ErrPreview) || errors.Is(err, ErrSame) {
		return nil
	}
	return err
}

// Query is a trimmed query parameter.
func Query(r *http.Request, name string) string { return strings.TrimSpace(r.URL.Query().Get(name)) }

// OnOff is the body of a sold-out switch.
type OnOff struct {
	IsAvailable *bool `json:"isAvailable"`
	// Until is when it is back by itself, on the outlet's own clock
	// ("2026-12-28T18:00"); null: until someone says so.
	Until *string `json:"until"`
}

// Validate implements httpx.Validator.
func (b *OnOff) Validate() []httpx.FieldError {
	if b.IsAvailable == nil {
		return []httpx.FieldError{{Field: "isAvailable", Message: "is required"}}
	}
	if *b.IsAvailable && b.Until != nil {
		return []httpx.FieldError{{Field: "until", Message: "only something sold out has one"}}
	}
	return nil
}

// Everywhere refuses a time on a switch for every outlet: each has its own clock.
func (b *OnOff) Everywhere() error {
	if b.Until != nil {
		return httpx.Validation(httpx.FieldError{Field: "until", Message: "only one outlet at a time can have one"})
	}
	return nil
}

// Switched is the audit of a sold-out switch.
func Switched(to bool) map[string]any {
	return map[string]any{"before": map[string]any{"isAvailable": !to}, "after": map[string]any{"isAvailable": to}}
}

// SwitchedAt is the audit of a sold-out switch at one outlet.
func SwitchedAt(was bool, wasUntil pgtype.Timestamp, to bool, until *time.Time) map[string]any {
	state := func(on bool, until any) map[string]any {
		s := map[string]any{"isAvailable": on}
		if !on {
			s["until"] = until
		}
		return s
	}
	return map[string]any{"before": state(was, Time(wasUntil)), "after": state(to, Time(store.TSPtr(until)))}
}

// Paging reads ?page and ?pageSize.
func Paging(r *http.Request, size, most int) (page, pageSize int, err error) {
	page, pageSize = 1, size
	for name, dst := range map[string]*int{"page": &page, "pageSize": &pageSize} {
		v := Query(r, name)
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1_000_000 {
			return 0, 0, httpx.Validation(httpx.FieldError{Field: name, Message: "must be a number from 1"})
		}
		*dst = n
	}
	return page, min(pageSize, most), nil
}

// Paged is one page of a list, under its name.
func Paged(name string, rows any, total int64, page, size int) map[string]any {
	return map[string]any{name: rows, "total": total, "page": page, "pageSize": size, "totalPages": max(1, (total+int64(size)-1)/int64(size))}
}

// Time is a nullable timestamp as the apps read it.
func Time(t pgtype.Timestamp) *httpx.Time {
	if !t.Valid {
		return nil
	}
	v := httpx.Time(t.Time)
	return &v
}

func csvCell(s string) string {
	// A leading formula character is quoted as text: a spreadsheet must not run what a merchant wrote.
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
