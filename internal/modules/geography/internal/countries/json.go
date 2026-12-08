package countries

import (
	"bytes"
	"encoding/json"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func timePtr(t pgtype.Timestamp) *httpx.Time {
	if !t.Valid {
		return nil
	}
	v := httpx.Time(t.Time)
	return &v
}

func floatPtr(f pgtype.Float8) *float64 {
	if !f.Valid {
		return nil
	}
	return &f.Float64
}

// timezones is a String[] column as Prisma returns it: never null (a NULL
// array, which the column allows, reads as []).
func timezones(t []string) []string {
	if t == nil {
		return []string{}
	}
	return t
}

// jsJSON is a jsonb value as Prisma returns it to Express: JSON.parse of
// Postgres's text, then JSON.stringify. Keys keep Postgres's order and
// numbers take JavaScript's form (1.50 → 1.5, 1e2 → 100). SQL NULL is null.
type jsJSON []byte

// MarshalJSON implements json.Marshaler.
func (j jsJSON) MarshalJSON() ([]byte, error) {
	if j == nil {
		return []byte("null"), nil
	}
	dec := json.NewDecoder(bytes.NewReader(j))
	dec.UseNumber()
	var buf bytes.Buffer
	if err := reencode(dec, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// reencode copies one JSON value from dec to buf token by token.
func reencode(dec *json.Decoder, buf *bytes.Buffer) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch t := tok.(type) {
	case json.Delim:
		closing := byte('}')
		if t == '[' {
			closing = ']'
		}
		buf.WriteByte(byte(t))
		for i := 0; dec.More(); i++ {
			if i > 0 {
				buf.WriteByte(',')
			}
			if t == '{' {
				key, err := dec.Token()
				if err != nil {
					return err
				}
				if err := writeString(buf, key.(string)); err != nil {
					return err
				}
				buf.WriteByte(':')
			}
			if err := reencode(dec, buf); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil { // the closing delimiter
			return err
		}
		buf.WriteByte(closing)
	case json.Number:
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil {
			return err
		}
		b, err := json.Marshal(f) // Go's float form is JavaScript's below 1e21
		if err != nil {
			return err
		}
		if f == 0 {
			b = []byte("0") // JSON.stringify(-0) is "0"
		}
		buf.Write(b)
	case string:
		return writeString(buf, t)
	case bool:
		buf.WriteString(strconv.FormatBool(t))
	case nil:
		buf.WriteString("null")
	}
	return nil
}

func writeString(buf *bytes.Buffer, s string) error {
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	buf.Truncate(buf.Len() - 1) // Encode's newline
	return nil
}
