package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
)

// Kind says which of the two document tables: a merchant's (and merchant
// applications') or an outlet's (and outlet applications').
type Kind string

const (
	Merchant Kind = "MERCHANT"
	Outlet   Kind = "OUTLET"
)

// Entity is the kind's audited document entity.
func (k Kind) Entity() string {
	if k == Outlet {
		return "OutletDocument"
	}
	return "MerchantDocument"
}

// ApplicationEntity is the kind's audited application entity.
func (k Kind) ApplicationEntity() string {
	if k == Outlet {
		return "OutletApplication"
	}
	return "MerchantApplication"
}

// Document statuses (DocumentStatus). In force: APPROVED, EXPIRED,
// INVALIDATED; waiting: PENDING, REJECTED ("sent back").
const (
	Pending     = "PENDING"
	Approved    = "APPROVED"
	Rejected    = "REJECTED"
	Expired     = "EXPIRED"
	Invalidated = "INVALIDATED"
	Superseded  = "SUPERSEDED"
	Withdrawn   = "WITHDRAWN"
)

// Document is one document of either table.
type Document struct {
	Kind                   Kind
	ID                     string
	OwnerID, ApplicationID string // the merchant or outlet; its application
	TypeID, TypeName       string
	Number, Name           *string
	StorageKey             string
	Size                   int
	MimeType               *string
	Status                 string
	IssueDate, ExpiryDate  *time.Time
	UploadedAt             time.Time
	ReviewedAt             *time.Time
	RejectionReason, Notes *string
	SupersededBy           *string
	SupersededAt           *time.Time
	Version                int
	SHA256                 *string
	SealedAt, HashedAt     *time.Time
	InvalidatedAt          *time.Time
	LastReminder           *int
}

// Waiting reports whether the document is in the pending slot, not in force.
func (d Document) Waiting() bool { return d.Status == Pending || d.Status == Rejected }

func toDoc(k Kind, r sqlc.MerchantDocumentsRow) Document {
	d := Document{Kind: k, ID: r.ID, OwnerID: r.OwnerId.String, ApplicationID: r.ApplicationId.String, TypeID: r.DocumentTypeId, TypeName: r.DocumentTypeName,
		Number: Ptr(r.DocumentNumber), Name: Ptr(r.DocumentName), StorageKey: r.StorageKey, Size: int(r.FileSize.Int32), MimeType: Ptr(r.MimeType), Status: r.Status,
		IssueDate: Time(r.IssueDate), ExpiryDate: Time(r.ExpiryDate), UploadedAt: r.UploadedAt.Time, ReviewedAt: Time(r.ReviewedAt),
		RejectionReason: Ptr(r.RejectionReason), Notes: Ptr(r.RevisionNotes), SupersededBy: Ptr(r.SupersededBy), SupersededAt: Time(r.SupersededAt),
		Version: int(r.Version), SHA256: Ptr(r.ContentSha256), SealedAt: Time(r.SealedAt), HashedAt: Time(r.HashedAt), InvalidatedAt: Time(r.InvalidatedAt)}
	if r.LastExpiryReminderDaysOut.Valid {
		n := int(r.LastExpiryReminderDaysOut.Int32)
		d.LastReminder = &n
	}
	return d
}

func mapDocs[T any](k Kind, rows []T, err error, conv func(T) sqlc.MerchantDocumentsRow) ([]Document, error) {
	out := make([]Document, len(rows))
	for i, r := range rows {
		out[i] = toDoc(k, conv(r))
	}
	return out, err
}

// Documents are the live documents of a merchant or an outlet.
func (k Kind) Documents(ctx context.Context, q *sqlc.Queries, ownerID string) ([]Document, error) {
	if k == Outlet {
		rows, err := q.OutletDocuments(ctx, ownerID)
		return mapDocs(k, rows, err, func(r sqlc.OutletDocumentsRow) sqlc.MerchantDocumentsRow { return sqlc.MerchantDocumentsRow(r) })
	}
	rows, err := q.MerchantDocuments(ctx, ownerID)
	return mapDocs(k, rows, err, func(r sqlc.MerchantDocumentsRow) sqlc.MerchantDocumentsRow { return r })
}

// ApplicationDocuments are an application's live documents.
func (k Kind) ApplicationDocuments(ctx context.Context, q *sqlc.Queries, applicationID string) ([]Document, error) {
	if k == Outlet {
		rows, err := q.OutletApplicationDocuments(ctx, applicationID)
		return mapDocs(k, rows, err, func(r sqlc.OutletApplicationDocumentsRow) sqlc.MerchantDocumentsRow {
			return sqlc.MerchantDocumentsRow(r)
		})
	}
	rows, err := q.MerchantApplicationDocuments(ctx, applicationID)
	return mapDocs(k, rows, err, func(r sqlc.MerchantApplicationDocumentsRow) sqlc.MerchantDocumentsRow {
		return sqlc.MerchantDocumentsRow(r)
	})
}

// Versions are every version of one type for an owner, or an application.
func (k Kind) Versions(ctx context.Context, q *sqlc.Queries, typeID, ownerID, applicationID string) ([]Document, error) {
	if k == Outlet {
		rows, err := q.OutletDocumentVersions(ctx, sqlc.OutletDocumentVersionsParams{DocumentTypeID: typeID, OwnerID: Text(ownerID), ApplicationID: Text(applicationID)})
		return mapDocs(k, rows, err, func(r sqlc.OutletDocumentVersionsRow) sqlc.MerchantDocumentsRow { return sqlc.MerchantDocumentsRow(r) })
	}
	rows, err := q.MerchantDocumentVersions(ctx, sqlc.MerchantDocumentVersionsParams{DocumentTypeID: typeID, OwnerID: Text(ownerID), ApplicationID: Text(applicationID)})
	return mapDocs(k, rows, err, func(r sqlc.MerchantDocumentVersionsRow) sqlc.MerchantDocumentsRow {
		return sqlc.MerchantDocumentsRow(r)
	})
}

// Document reads one, superseded or not; pgx.ErrNoRows when missing.
func (k Kind) Document(ctx context.Context, q *sqlc.Queries, id string) (Document, error) {
	if k == Outlet {
		r, err := q.OutletDocumentByID(ctx, id)
		return toDoc(k, sqlc.MerchantDocumentsRow(r)), err
	}
	r, err := q.MerchantDocumentByID(ctx, id)
	return toDoc(k, sqlc.MerchantDocumentsRow(r)), err
}

// Lock locks one and reads it under the lock.
func (k Kind) Lock(ctx context.Context, q *sqlc.Queries, id string) (Document, error) {
	lock := q.LockMerchantDocument
	if k == Outlet {
		lock = q.LockOutletDocument
	}
	if _, err := lock(ctx, id); err != nil {
		return Document{}, err
	}
	return k.Document(ctx, q, id)
}

// NewDocument is a sealed upload being recorded.
type NewDocument struct {
	OwnerID, ApplicationID, TypeID, MerchantUserID string
	Number, Name                                   *string
	StorageKey, MimeType, SHA256, ETag, UploadID   string
	Size, Version                                  int
	IssueDate, ExpiryDate                          *time.Time
	At                                             time.Time
}

// Insert records a new PENDING document.
func (k Kind) Insert(ctx context.Context, q *sqlc.Queries, d NewDocument) (string, error) {
	p := sqlc.InsertMerchantDocumentParams{OwnerID: Text(d.OwnerID), ApplicationID: Text(d.ApplicationID), DocumentTypeID: d.TypeID, DocumentNumber: TextPtr(d.Number),
		StorageKey: d.StorageKey, DocumentName: TextPtr(d.Name), FileSize: int32(d.Size), MimeType: d.MimeType, //nolint:gosec // at most 10 MB
		IssueDate: TSPtr(d.IssueDate), ExpiryDate: TSPtr(d.ExpiryDate), Now: TS(d.At), Version: int32(d.Version), //nolint:gosec // a small count
		MerchantUserID: d.MerchantUserID, UploadID: d.UploadID, ContentSha256: d.SHA256, ContentEtag: d.ETag}
	if k == Outlet {
		return q.InsertOutletDocument(ctx, sqlc.InsertOutletDocumentParams(p))
	}
	return q.InsertMerchantDocument(ctx, p)
}

// Supersede closes a document in favour of byID ("": not known yet; see Name).
func (k Kind) Supersede(ctx context.Context, q *sqlc.Queries, id, byID string, at time.Time) error {
	if k == Outlet {
		return Stale(q.SupersedeOutletDocument(ctx, sqlc.SupersedeOutletDocumentParams{ID: id, ByID: Text(byID), Now: TS(at)}))
	}
	return Stale(q.SupersedeMerchantDocument(ctx, sqlc.SupersedeMerchantDocumentParams{ID: id, ByID: Text(byID), Now: TS(at)}))
}

// Name records which document replaced id: it exists only after the slot is free.
func (k Kind) Name(ctx context.Context, q *sqlc.Queries, id, byID string, at time.Time) error {
	if k == Outlet {
		return q.NameOutletDocumentSuccessor(ctx, sqlc.NameOutletDocumentSuccessorParams{ID: id, ByID: byID, Now: TS(at)})
	}
	return q.NameMerchantDocumentSuccessor(ctx, sqlc.NameMerchantDocumentSuccessorParams{ID: id, ByID: byID, Now: TS(at)})
}

// Withdraw takes back a document a reviewer may have seen: its row and file stay.
func (k Kind) Withdraw(ctx context.Context, q *sqlc.Queries, id string, at time.Time) error {
	if k == Outlet {
		return Stale(q.WithdrawOutletDocument(ctx, sqlc.WithdrawOutletDocumentParams{ID: id, Now: TS(at)}))
	}
	return Stale(q.WithdrawMerchantDocument(ctx, sqlc.WithdrawMerchantDocumentParams{ID: id, Now: TS(at)}))
}

// DeleteDraft deletes a document of an application never submitted.
func (k Kind) DeleteDraft(ctx context.Context, q *sqlc.Queries, id string) error {
	if k == Outlet {
		return Stale(q.DeleteOutletDraftDocument(ctx, id))
	}
	return Stale(q.DeleteMerchantDraftDocument(ctx, id))
}

// Decision is what a decision writes on the document it is about.
type Decision struct {
	ID              string
	Version         int
	Was, To         string
	Reason, Message *string // the merchant's words, for a document sent back or invalidated
	At              time.Time
}

// Decide moves a document, only if it is still the version and status decided on.
func (k Kind) Decide(ctx context.Context, q *sqlc.Queries, d Decision) error {
	p := sqlc.DecideMerchantDocumentParams{ID: d.ID, Version: int32(d.Version), Was: d.Was, Status: d.To, Now: TS(d.At), //nolint:gosec // a small count
		RejectionReason: TextPtr(d.Reason), RevisionNotes: TextPtr(d.Message)}
	if k == Outlet {
		return Stale(q.DecideOutletDocument(ctx, sqlc.DecideOutletDocumentParams(p)))
	}
	return Stale(q.DecideMerchantDocument(ctx, p))
}

// Expire marks an approved document whose last day is over.
func (k Kind) Expire(ctx context.Context, q *sqlc.Queries, id string, at time.Time) error {
	if k == Outlet {
		_, err := q.ExpireOutletDocument(ctx, sqlc.ExpireOutletDocumentParams{ID: id, Now: TS(at)})
		return err
	}
	_, err := q.ExpireMerchantDocument(ctx, sqlc.ExpireMerchantDocumentParams{ID: id, Now: TS(at)})
	return err
}

// Remind records the tightest reminder sent.
func (k Kind) Remind(ctx context.Context, q *sqlc.Queries, id string, days int, at time.Time) error {
	if k == Outlet {
		return q.MarkOutletReminder(ctx, sqlc.MarkOutletReminderParams{ID: id, Days: int32(days), Now: TS(at)}) //nolint:gosec // 0..60
	}
	return q.MarkMerchantReminder(ctx, sqlc.MarkMerchantReminderParams{ID: id, Days: int32(days), Now: TS(at)}) //nolint:gosec // 0..60
}

// Attach gives an approved application's documents to its merchant or outlet,
// closing those they replace.
func (k Kind) Attach(ctx context.Context, q *sqlc.Queries, applicationID, ownerID string, at time.Time) error {
	if k == Outlet {
		if _, err := q.SupersedeOutletDocumentsOnApproval(ctx, sqlc.SupersedeOutletDocumentsOnApprovalParams{ApplicationID: applicationID, OwnerID: ownerID, Now: TS(at)}); err != nil {
			return err
		}
		_, err := q.AttachOutletDocuments(ctx, sqlc.AttachOutletDocumentsParams{ApplicationID: applicationID, OwnerID: ownerID, Now: TS(at)})
		return err
	}
	if _, err := q.SupersedeMerchantDocumentsOnApproval(ctx, sqlc.SupersedeMerchantDocumentsOnApprovalParams{ApplicationID: applicationID, OwnerID: ownerID, Now: TS(at)}); err != nil {
		return err
	}
	_, err := q.AttachMerchantDocuments(ctx, sqlc.AttachMerchantDocumentsParams{ApplicationID: applicationID, OwnerID: ownerID, Now: TS(at)})
	return err
}

// DecisionRow is one recorded decision.
type DecisionRow = sqlc.MerchantDocumentDecisionsRow

// Decisions are the recorded decisions on the documents, newest first.
func (k Kind) Decisions(ctx context.Context, q *sqlc.Queries, ids []string) ([]DecisionRow, error) {
	if k == Outlet {
		rows, err := q.OutletDocumentDecisions(ctx, ids)
		out := make([]DecisionRow, len(rows))
		for i, r := range rows {
			out[i] = DecisionRow(r)
		}
		return out, err
	}
	return q.MerchantDocumentDecisions(ctx, ids)
}

// Slots splits live documents by type into the one in force and the one
// waiting. An application's documents fill both the same way.
func Slots(ds []Document) (current, pending map[string]*Document) {
	current, pending = map[string]*Document{}, map[string]*Document{}
	for i := range ds {
		if ds[i].Waiting() {
			pending[ds[i].TypeID] = &ds[i]
		} else {
			current[ds[i].TypeID] = &ds[i]
		}
	}
	return current, pending
}

// NextVersion is the version after the highest of the live documents of a type
// and the given ones.
func NextVersion(ds []Document) int {
	if len(ds) == 0 {
		return 1
	}
	return slices.MaxFunc(ds, func(a, b Document) int { return a.Version - b.Version }).Version + 1
}

// SetOwner names the application an ApplicationRequirementSet is for.
func (k Kind) SetOwner(applicationID string) (merchant, outlet pgtype.Text) {
	if k == Outlet {
		return pgtype.Text{}, Text(applicationID)
	}
	return Text(applicationID), pgtype.Text{}
}
