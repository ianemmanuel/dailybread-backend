// Package backfill brings what existed before Part 3 under its rules, once:
// the applications under way get the requirement set they are judged by, and
// files stored before they were hashed on arrival get a hash. Both skip what
// is already done, so a run can stop and start again.
package backfill

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/applications"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/evidence"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
)

// Report is what a run did.
type Report struct {
	// Snapshots written, and applications that had one.
	Snapshots, SnapshotsKept int
	// Files hashed, and those that could not be read (each is logged).
	Hashed, Unreadable int
	// FilesSkipped: storage is not configured, so no file was looked at.
	// Skipped is how many still wait for their hash because of that.
	FilesSkipped bool
	Skipped      int
}

// Err says what is left undone, nil when nothing is: files not looked at or
// not read are not hashed, whatever else the run did.
func (r Report) Err() error {
	switch {
	case r.Skipped > 0:
		return fmt.Errorf("%d files were not hashed: storage is not configured (set the R2_* variables and run again)", r.Skipped)
	case r.Unreadable > 0:
		return fmt.Errorf("%d of %d files could not be read and were not hashed (see the log; run again to retry them)", r.Unreadable, r.Unreadable+r.Hashed)
	}
	return nil
}

const pageSize = 100

type file struct{ id, key string }

type source struct {
	name string
	page func(ctx context.Context, after string) ([]file, error)
	mark func(ctx context.Context, q *sqlc.Queries, id, sum, etag string, now time.Time) (int64, error)
}

func sources(q *sqlc.Queries) []source {
	return []source{
		{"MerchantDocument", func(ctx context.Context, after string) ([]file, error) {
			rows, err := q.UnhashedMerchantDocuments(ctx, sqlc.UnhashedMerchantDocumentsParams{AfterID: after, PageSize: pageSize})
			out := make([]file, len(rows))
			for i, r := range rows {
				out[i] = file{r.ID, r.StorageKey}
			}
			return out, err
		}, func(ctx context.Context, q *sqlc.Queries, id, sum, etag string, now time.Time) (int64, error) {
			return q.HashMerchantDocument(ctx, sqlc.HashMerchantDocumentParams{ID: id, ContentSha256: sum, ContentEtag: etag, Now: store.TS(now)})
		}},
		{"OutletDocument", func(ctx context.Context, after string) ([]file, error) {
			rows, err := q.UnhashedOutletDocuments(ctx, sqlc.UnhashedOutletDocumentsParams{AfterID: after, PageSize: pageSize})
			out := make([]file, len(rows))
			for i, r := range rows {
				out[i] = file{r.ID, r.StorageKey}
			}
			return out, err
		}, func(ctx context.Context, q *sqlc.Queries, id, sum, etag string, now time.Time) (int64, error) {
			return q.HashOutletDocument(ctx, sqlc.HashOutletDocumentParams{ID: id, ContentSha256: sum, ContentEtag: etag, Now: store.TS(now)})
		}},
		{"InspectionEvidence", func(ctx context.Context, after string) ([]file, error) {
			rows, err := q.UnhashedInspectionEvidence(ctx, sqlc.UnhashedInspectionEvidenceParams{AfterID: after, PageSize: pageSize})
			out := make([]file, len(rows))
			for i, r := range rows {
				out[i] = file{r.ID, r.StorageKey}
			}
			return out, err
		}, func(ctx context.Context, q *sqlc.Queries, id, sum, etag string, now time.Time) (int64, error) {
			return q.HashInspectionEvidence(ctx, sqlc.HashInspectionEvidenceParams{ID: id, ContentSha256: sum, ContentEtag: etag, Now: store.TS(now)})
		}},
	}
}

// Run backfills. A file that cannot be read is reported and left for the next
// run; it never stops the others.
func Run(ctx context.Context, s *store.Store, files *evidence.Files, apps ports.Applications, now func() time.Time, log *slog.Logger) (Report, error) {
	var rep Report
	var err error
	if rep.Snapshots, rep.SnapshotsKept, err = applications.Backfill(ctx, s, apps, now()); err != nil {
		return rep, err
	}
	if files == nil || files.Objects == nil || !files.Objects.Enabled() {
		rep.FilesSkipped = true
		n, err := s.Q.CountUnhashedFiles(ctx)
		rep.Skipped = int(n)
		return rep, err
	}
	for _, src := range sources(s.Q) {
		after := ""
		for {
			page, err := src.page(ctx, after)
			if err != nil {
				return rep, err
			}
			for _, f := range page {
				if err := ctx.Err(); err != nil {
					return rep, err
				}
				after = f.id
				sum, etag, err := files.Hash(ctx, f.key)
				if err != nil {
					rep.Unreadable++
					log.WarnContext(ctx, "file not hashed", slog.String("table", src.name), slog.String("id", f.id), slog.Any("err", err))
					continue
				}
				at := now()
				err = s.Write(ctx, func(tx *store.Tx) error {
					n, err := src.mark(ctx, tx.Q, f.id, sum, etag, at)
					if err != nil || n == 0 {
						return err
					}
					rep.Hashed++
					return tx.Audit(ctx, store.System, "evidence.hashed", src.name, f.id, nil,
						map[string]any{"contentSha256": sum, "integrityFrom": at.UTC().Format(time.RFC3339), "reason": "stored before files were sealed"}, at)
				})
				if err != nil {
					return rep, err
				}
			}
			if len(page) < pageSize {
				break
			}
		}
	}
	return rep, nil
}
