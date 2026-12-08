package countries

import (
	"bytes"
	"encoding/json"
	"testing"
)

// encode is how httpx writes a response: HTML escaping off, as JSON.stringify.
func encode(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return string(bytes.TrimSuffix(buf.Bytes(), []byte{10})), err // Encode's newline
}

// What JSON.stringify(JSON.parse(text)) gives for Postgres's jsonb text.
func TestJSJSONIsWhatJavaScriptPrints(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"north": -1.20, "south": -1.5, "east": 36.90, "west": 1e1}`, `{"north":-1.2,"south":-1.5,"east":36.9,"west":10}`},
		{`{"b": 1, "a": [1.0, -0.0, 2e-7, 1e21, true, null, "x<y&z"]}`, `{"b":1,"a":[1,0,2e-7,1e+21,true,null,"x<y&z"]}`},
		{`[]`, `[]`},
		{`{}`, `{}`},
		{`"\u00e9"`, `"é"`},
	} {
		b, err := encode(jsJSON(c.in))
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if b != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.in, b, c.want)
		}
	}
	if b, _ := encode(jsJSON(nil)); b != "null" {
		t.Errorf("SQL NULL: got %s", b)
	}
}
