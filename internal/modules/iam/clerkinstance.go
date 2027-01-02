package iam

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/token"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// instanceTimeout bounds the whole check: an unreachable Clerk must not hold up a start.
const instanceTimeout = 8 * time.Second

// instance is a realm's two ways to its Clerk instance, configured apart.
type instance struct {
	realm auth.Audience
	keys  *token.Verifier  // by the issuer's key set
	api   *clerkapi.Client // by the secret key
}

// CheckClerkInstances refuses a realm whose secret key belongs to another Clerk instance
// than its tokens. Such a key answers, truthfully, that it has no such user, for every user:
// a closed customer's sign-in would be recorded as deleted and live on. The two are the same
// instance when they publish a signing key in common.
//
// Only an answer from both that has none in common is an error. Where Clerk could not be
// asked nothing is known, which is logged and lets the server start.
func (m *Module) CheckClerkInstances(ctx context.Context, log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(ctx, instanceTimeout)
	defer cancel()
	found := make([]error, len(m.instances))
	done := make(chan struct{})
	for i, in := range m.instances {
		go func() {
			defer func() { done <- struct{}{} }()
			signs, err := in.keys.KeyIDs(ctx)
			var owns []string
			if err == nil {
				owns, err = in.api.KeyIDs(ctx)
			}
			if err != nil || len(owns) == 0 || len(signs) == 0 {
				log.Warn("Could not check that the realm's Clerk secret key belongs to its issuer", slog.String("realm", string(in.realm)), slog.Any("err", err))
				return
			}
			if !slices.ContainsFunc(owns, func(kid string) bool { return slices.Contains(signs, kid) }) {
				p := "CLERK_" + strings.ToUpper(string(in.realm)) + "_"
				found[i] = fmt.Errorf("%sSECRET_KEY belongs to another Clerk instance than %sISSUER and %sJWKS_URL", p, p, p) // never the value
			}
		}()
	}
	for range m.instances {
		<-done
	}
	return errors.Join(found...)
}
