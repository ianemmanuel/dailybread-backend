package session

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
)

// ErrNoAddress: the customer has no such address, whoever else may.
var ErrNoAddress = errors.New("customer: no such address")

// Pin is where one of the customer's own addresses is.
func Pin(ctx context.Context, db DB, customerID, addressID string) (geography.EvalPoint, error) {
	p, err := sqlc.New(db).AddressPin(ctx, sqlc.AddressPinParams{ID: addressID, CustomerID: customerID})
	if errors.Is(err, pgx.ErrNoRows) {
		return geography.EvalPoint{}, ErrNoAddress
	}
	return geography.EvalPoint{Latitude: p.Latitude, Longitude: p.Longitude}, err
}
