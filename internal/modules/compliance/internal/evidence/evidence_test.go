package evidence

import (
	"context"
	"errors"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
)

type signer struct {
	ports.Objects
	size int64
}

func (*signer) Enabled() bool { return true }

func (s *signer) PresignPutSized(_ context.Context, _, _ string, size int64) (string, error) {
	s.size = size
	return "https://bucket.example/put", nil
}

func TestAnUploadAddressIsForItsSize(t *testing.T) {
	for _, c := range []struct {
		size int64
		want error
	}{{0, errSize}, {-1, errSize}, {MaxBytes + 1, errLarge}, {1, nil}, {MaxBytes, nil}} {
		s := &signer{}
		_, err := (&Files{Objects: s}).Begin(context.Background(), "merchant/m", "application/pdf", c.size, DocumentTypes)
		if !errors.Is(err, c.want) || err == nil && s.size != c.size || err != nil && s.size != 0 {
			t.Errorf("%d bytes: %v, signed for %d", c.size, err, s.size)
		}
	}
}
