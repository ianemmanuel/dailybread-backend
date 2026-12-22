// Package applications is Compliance's answer about applications (merchant
// PLAN 2.2-2.5): which documents a merchant or outlet application needs,
// where each stands, and handing an approved application's documents to the
// merchant or outlet. Every call runs in the caller's transaction, so an
// approval and its documents commit together.
//
// An approved application is not a cleared outlet: clearance stays the
// clearance package's own decision, made from the outlet's documents.
package applications

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/clearance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
)

// DB is the caller's transaction (or a pool, for a read).
type DB = sqlc.DBTX

// Document is an application's current document of one type.
type Document struct {
	ID              string
	DocumentTypeID  string
	DocumentNumber  string
	StorageKey      string
	DocumentName    string
	FileSize        int
	MimeType        string
	Status          string
	IssueDate       *time.Time
	ExpiryDate      *time.Time
	UploadedAt      time.Time
	ReviewedAt      *time.Time
	RejectionReason string
	RevisionNotes   string
	Version         int
}

// Requirement is one document type an application is asked for.
type Requirement struct {
	DocumentTypeID string
	Name           string
	Description    string
	Instructions   string
	RequiresExpiry bool
	Required       bool
	// Overridable: an authorised approver may approve without it, with a
	// recorded justification. A CRITICAL requirement never is.
	Overridable bool
	// Standing is the clearance rule's item status (MISSING, PENDING_REVIEW,
	// APPROVED, EXPIRED, REJECTED).
	Standing string
	Document *Document
}

func at(t pgtype.Timestamp) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

type docRow = sqlc.MerchantApplicationDocumentsRow

func toDocument(r docRow) *Document {
	return &Document{ID: r.ID, DocumentTypeID: r.DocumentTypeId, DocumentNumber: r.DocumentNumber.String, StorageKey: r.StorageKey,
		DocumentName: r.DocumentName.String, FileSize: int(r.FileSize.Int32), MimeType: r.MimeType.String, Status: r.Status,
		IssueDate: at(r.IssueDate), ExpiryDate: at(r.ExpiryDate), UploadedAt: r.UploadedAt.Time, ReviewedAt: at(r.ReviewedAt),
		RejectionReason: r.RejectionReason.String, RevisionNotes: r.RevisionNotes.String, Version: int(r.Version)}
}

// requirement pairs a type with its document: the later one stands.
func requirement(r sqlc.MerchantRequirementsRow, docs map[string]*Document, now time.Time) Requirement {
	d := docs[r.ID]
	out := Requirement{DocumentTypeID: r.ID, Name: r.Name, Description: r.Description.String, Instructions: r.Instructions.String,
		RequiresExpiry: r.RequiresExpiry, Required: r.IsRequired, Overridable: r.Severity != "CRITICAL", Document: d,
		Standing: clearance.Missing}
	if d != nil {
		out.Standing = clearance.Standing(d.Status, d.ExpiryDate, now)
	}
	return out
}

// ForMerchant is what a merchant application needs, by name.
func ForMerchant(ctx context.Context, db DB, applicationID, countryID, merchantTypeID string, now time.Time) ([]Requirement, error) {
	q := sqlc.New(db)
	reqs, err := q.MerchantRequirements(ctx, sqlc.MerchantRequirementsParams{MerchantTypeID: merchantTypeID, CountryID: countryID})
	if err != nil {
		return nil, err
	}
	rows, err := q.MerchantApplicationDocuments(ctx, applicationID)
	if err != nil {
		return nil, err
	}
	docs := map[string]*Document{}
	for _, r := range rows {
		docs[r.DocumentTypeId] = toDocument(r)
	}
	out := make([]Requirement, len(reqs))
	for i, r := range reqs {
		out[i] = requirement(r, docs, now)
	}
	return out, nil
}

// ForOutlet is what an outlet application needs in its city. outletID is the
// outlet a reassessment is about ("" for a new outlet): a document it already
// has answers a requirement the application adds nothing for.
func ForOutlet(ctx context.Context, db DB, applicationID, outletID, countryID, cityID, merchantTypeID string, now time.Time) ([]Requirement, error) {
	q := sqlc.New(db)
	reqs, err := q.OutletApplicationRequirements(ctx, sqlc.OutletApplicationRequirementsParams{
		Now: ts(now), MerchantTypeID: merchantTypeID, CountryID: countryID, CityID: cityID})
	if err != nil {
		return nil, err
	}
	rows, err := q.OutletApplicationDocuments(ctx, sqlc.OutletApplicationDocumentsParams{
		OutletApplicationID: applicationID, OutletID: pgtype.Text{String: outletID, Valid: outletID != ""}})
	if err != nil {
		return nil, err
	}
	docs := map[string]*Document{}
	for _, r := range rows {
		docs[r.DocumentTypeId] = toDocument(docRow(r))
	}
	out := make([]Requirement, len(reqs))
	for i, r := range reqs {
		out[i] = requirement(sqlc.MerchantRequirementsRow(r), docs, now)
	}
	return out, nil
}

func ts(t time.Time) pgtype.Timestamp { return pgtype.Timestamp{Time: t.UTC(), Valid: true} }

// AttachToMerchant gives an approved application's documents to its merchant.
func AttachToMerchant(ctx context.Context, db DB, applicationID, merchantID string, now time.Time) error {
	_, err := sqlc.New(db).AttachMerchantDocuments(ctx, sqlc.AttachMerchantDocumentsParams{MerchantID: merchantID, Now: ts(now), ApplicationID: applicationID})
	return err
}

// AttachToOutlet gives an approved outlet application's documents to its
// outlet; the outlet's current documents of the same types are superseded.
func AttachToOutlet(ctx context.Context, db DB, applicationID, outletID string, now time.Time) error {
	q := sqlc.New(db)
	if _, err := q.SupersedeOutletDocuments(ctx, sqlc.SupersedeOutletDocumentsParams{Now: ts(now), OutletID: outletID, OutletApplicationID: applicationID}); err != nil {
		return err
	}
	_, err := q.AttachOutletDocuments(ctx, sqlc.AttachOutletDocumentsParams{OutletID: outletID, Now: ts(now), OutletApplicationID: applicationID})
	return err
}

// DiscardDraft deletes a never-submitted application's documents and returns
// their storage keys, for the caller to delete after its commit.
func DiscardDraft(ctx context.Context, db DB, applicationID string) ([]string, error) {
	return sqlc.New(db).DeleteDraftMerchantDocuments(ctx, applicationID)
}
