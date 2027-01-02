package clerkapi

import (
	"context"
	"net/http"
)

// KeyIDs are the ids of the keys the secret key's own Clerk instance signs session tokens
// with (GET /jwks): they say which instance the secret key belongs to.
func (c *Client) KeyIDs(ctx context.Context) ([]string, error) {
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
		} `json:"keys"`
	}
	if err := c.do(ctx, http.MethodGet, "/jwks", "", nil, &set); err != nil {
		return nil, err
	}
	out := []string{}
	for _, k := range set.Keys {
		if k.Kid != "" {
			out = append(out, k.Kid)
		}
	}
	return out, nil
}
