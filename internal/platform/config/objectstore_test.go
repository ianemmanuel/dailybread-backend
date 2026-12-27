package config

import (
	"maps"
	"strings"
	"testing"
)

func TestPublicStore(t *testing.T) {
	whole := map[string]string{"R2_PUBLIC_ENDPOINT": "https://account.r2.cloudflarestorage.com", "R2_PUBLIC_ACCESS_KEY_ID": "id",
		"R2_PUBLIC_SECRET_ACCESS_KEY": strings.Repeat("x", 8), "R2_PUBLIC_BUCKET_NAME": "media", "R2_PUBLIC_CDN_URL": "https://media.example.test"}
	for name, c := range map[string]struct {
		set    map[string]string
		on, ok bool
	}{
		"whole":                         {nil, true, true},
		"a bucket in the endpoint":      {map[string]string{"R2_PUBLIC_ENDPOINT": "https://account.r2.cloudflarestorage.com/media"}, false, false},
		"no key":                        {map[string]string{"R2_PUBLIC_ACCESS_KEY_ID": ""}, false, false},
		"the storage API as the origin": {map[string]string{"R2_PUBLIC_CDN_URL": "https://account.r2.cloudflarestorage.com"}, false, false},
		"an origin that is not a URL":   {map[string]string{"R2_PUBLIC_CDN_URL": "media"}, false, false},
	} {
		env := maps.Clone(whole)
		maps.Copy(env, c.set)
		o, errs := loadPublicStore(func(k, def string) string {
			if v := env[k]; v != "" {
				return v
			}
			return def
		})
		if o.Enabled != c.on || (len(errs) == 0) != c.ok {
			t.Errorf("%s: enabled %v, %v", name, o.Enabled, errs)
		}
	}
	if o, errs := loadPublicStore(func(_, def string) string { return def }); o.Enabled || len(errs) != 0 {
		t.Errorf("unset: %v %v", o.Enabled, errs)
	}
}
