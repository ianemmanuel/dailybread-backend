package objectstore

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
)

// The profile-media key rules, identical to the Express backend's
// (r2.service.ts generateProfileMediaKey, merchant.profileMedia.ts
// assertOwnedProfileMediaKey): the merchant id in the key is what proves, at
// submit and at discard, that a key is the caller's.
const profileMediaRoot = "profile-media"

// ProfileMediaKinds are the images a profile holds.
var ProfileMediaKinds = []string{"logo", "cover"}

// Key errors, for the caller to map to its HTTP answers.
var (
	ErrMissingKey = errors.New("storageKey is required")           // 400 MISSING_FIELDS
	ErrInvalidKey = errors.New("invalid storage key")              // 400 INVALID_STORAGE_KEY
	ErrNotOwned   = errors.New("that file does not belong to you") // 403 FORBIDDEN
)

// IsProfileMediaKind reports whether kind is one a profile holds.
func IsProfileMediaKind(kind string) bool {
	for _, k := range ProfileMediaKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// ProfileMediaKey is a fresh key for the merchant's logo or cover:
// profile-media/<kind>/<merchantId>/<uuid>[.ext].
func ProfileMediaKey(kind, merchantID, ext string) string {
	if ext != "" {
		ext = "." + ext
	}
	return profileMediaRoot + "/" + kind + "/" + merchantID + "/" + newID() + ext
}

// OwnedProfileMediaKey proves key belongs to merchantID before anything is
// done with it: exactly profile-media/<kind>/<merchantId>/<file>, one segment
// after the merchant, no traversal. Without it, a submitted key would be a
// read-anything and delete-anything primitive.
func OwnedProfileMediaKey(key, merchantID string) error {
	if key == "" {
		return ErrMissingKey
	}
	if strings.Contains(key, "..") || strings.Contains(key, "//") {
		return ErrInvalidKey
	}
	p := strings.Split(key, "/")
	if len(p) != 4 || p[0] != profileMediaRoot || !IsProfileMediaKind(p[1]) || p[2] != merchantID || p[3] == "" {
		return ErrNotOwned
	}
	return nil
}

// newID is a random UUID v4 (the key's unguessable file name).
func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // the system's randomness is gone: nothing safe to do
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
