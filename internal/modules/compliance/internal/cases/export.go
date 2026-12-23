package cases

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
)

func raw(b []byte) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("null")
	}
	return b
}

// csvCell writes one cell. A leading formula character is quoted as text: a
// spreadsheet must not run a merchant's input.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		s = "'" + s
	}
	if strings.ContainsAny(s, "\",\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

const exportPage, exportMax = 500, 20000

// Export: GET …/export: the overview's cases, as CSV.
func (h *Handlers) Export(w http.ResponseWriter, r *http.Request) error {
	a, now := ports.AdminOf(r), h.now()
	f, err := h.filter(r, a)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("Merchant,Outlet,Merchant Status,Document Type,Issue Status,Severity,In Grace Period,Expiry Date,Case Status,Assigned To,Escalated By,Waived,Waiver Reason,Waiver Expires")
	for off := 0; off < exportMax; off += exportPage {
		rows, err := h.Store.Q.Cases(r.Context(), f.rows(exportPage, off, now))
		if err != nil {
			return err
		}
		is, err := h.present(r.Context(), a, rows, now)
		if err != nil {
			return err
		}
		for i, x := range is {
			expiry, reason, until := "", "", ""
			if x.ExpiryDate != nil {
				expiry = time.Time(*x.ExpiryDate).UTC().Format(time.DateOnly)
			}
			if x.Waiver != nil {
				reason, until = x.Waiver.Reason, time.Time(*x.Waiver.ExpiresAt).UTC().Format(time.DateOnly)
			}
			cells := []string{rows[i].LegalBusinessName, rows[i].OutletName.String, rows[i].MerchantStatus, rows[i].DocumentTypeName, x.IssueStatus, x.Severity, strconv.FormatBool(x.InGrace),
				expiry, x.Case.Status, str(x.Case.AssignedReviewerName), str(x.Case.EscalatedByName), strconv.FormatBool(x.Waiver != nil), reason, until}
			for j := range cells {
				cells[j] = csvCell(cells[j])
			}
			b.WriteString("\r\n" + strings.Join(cells, ","))
		}
		if len(rows) < exportPage {
			break
		}
	}
	// Who exported a country's compliance list is itself worth a record.
	if err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		return tx.Audit(r.Context(), a.By(), "compliance_case.exported", entity, "", nil, map[string]any{"countryId": store.Ptr(f.CountryID)}, now)
	}); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="merchant-compliance-`+now.Format(time.DateOnly)+`.csv"`)
	w.WriteHeader(http.StatusOK)
	_, err = w.Write([]byte(b.String()))
	return err
}
