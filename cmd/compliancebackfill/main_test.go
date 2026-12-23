package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance"
)

func TestReport(t *testing.T) {
	for _, c := range []struct {
		name string
		rep  compliance.BackfillReport
		err  error
		code int
		says string
	}{
		{"all done", compliance.BackfillReport{Snapshots: 2, Hashed: 3}, nil, 0, ""},
		{"no storage, files waiting", compliance.BackfillReport{Snapshots: 2, FilesSkipped: true, Skipped: 7}, nil, 1, "7 files were not hashed"},
		{"no storage, nothing to hash", compliance.BackfillReport{FilesSkipped: true}, nil, 0, ""},
		{"some unreadable", compliance.BackfillReport{Hashed: 3, Unreadable: 1}, nil, 1, "1 of 4 files"},
		{"stopped", compliance.BackfillReport{}, errors.New("no database"), 1, "no database"},
	} {
		var out, errs bytes.Buffer
		if code := report(&out, &errs, c.rep, c.err); code != c.code || !strings.Contains(errs.String(), c.says) || (c.says == "") != (errs.Len() == 0) {
			t.Errorf("%s: exit %d, %q", c.name, code, errs.String())
		}
	}
}
