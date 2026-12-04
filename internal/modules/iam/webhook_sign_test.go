package iam_test

import (
	"net/http"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest"
)

func signFor(secret, id string, at time.Time, body []byte) (http.Header, error) {
	return iamtest.SignWebhook(secret, id, at, body)
}
