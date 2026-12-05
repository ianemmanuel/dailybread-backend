package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// JSONDiff says WHERE two bodies differ (path, Kind, key order, lengths)
// without printing a string value: bodies hold names and emails. Numbers and
// booleans are shown; they are not personal.
func JSONDiff(a, b []byte) []string {
	x, errA := ParseOrdered(a)
	y, errB := ParseOrdered(b)
	if errA != nil || errB != nil {
		return []string{fmt.Sprintf("body not JSON (express ok=%v, go ok=%v)", errA == nil, errB == nil)}
	}
	var out []string
	diffNode("$", x, y, &out)
	if len(out) == 0 {
		out = append(out, "same JSON, different bytes (whitespace or escaping)")
	}
	return out
}

// Node is a JSON value with its object keys in document order.
type Node struct {
	Kind string // object array string number bool null
	Keys []string
	Vals []*Node
	Lit  string
}

// ParseOrdered parses b keeping key order and numbers as written.
func ParseOrdered(b []byte) (*Node, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	return readNode(dec)
}

func readNode(dec *json.Decoder) (*Node, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch v := t.(type) {
	case json.Delim:
		n := &Node{Kind: "array"}
		if v == '{' {
			n.Kind = "object"
		}
		for dec.More() {
			if n.Kind == "object" {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				n.Keys = append(n.Keys, k.(string))
			}
			c, err := readNode(dec)
			if err != nil {
				return nil, err
			}
			n.Vals = append(n.Vals, c)
		}
		_, err := dec.Token()
		return n, err
	case string:
		return &Node{Kind: "string", Lit: v}, nil
	case json.Number:
		return &Node{Kind: "number", Lit: v.String()}, nil
	case bool:
		return &Node{Kind: "bool", Lit: fmt.Sprint(v)}, nil
	default:
		return &Node{Kind: "null"}, nil
	}
}

// DiffNodes is JSONDiff over two parsed (and possibly normalised) trees: at
// most eight differences, none printing a string value.
func DiffNodes(path string, a, b *Node) []string {
	var out []string
	diffNode(path, a, b, &out)
	return out
}

func diffNode(path string, a, b *Node, out *[]string) {
	if len(*out) >= 8 {
		return
	}
	if a.Kind != b.Kind {
		*out = append(*out, fmt.Sprintf("%s: %s vs %s", path, a.Kind, b.Kind))
		return
	}
	switch a.Kind {
	case "string":
		if a.Lit != b.Lit {
			*out = append(*out, fmt.Sprintf("%s: string differs (length %d vs %d)", path, len(a.Lit), len(b.Lit)))
		}
	case "number", "bool":
		if a.Lit != b.Lit {
			*out = append(*out, fmt.Sprintf("%s: %s vs %s", path, a.Lit, b.Lit))
		}
	case "array":
		if len(a.Vals) != len(b.Vals) {
			*out = append(*out, fmt.Sprintf("%s: length %d vs %d", path, len(a.Vals), len(b.Vals)))
		}
		for i := 0; i < len(a.Vals) && i < len(b.Vals); i++ {
			diffNode(fmt.Sprintf("%s[%d]", path, i), a.Vals[i], b.Vals[i], out)
		}
	case "object":
		ia, ib := index(a.Keys), index(b.Keys)
		var onlyA, onlyB []string
		for _, k := range a.Keys {
			if _, ok := ib[k]; !ok {
				onlyA = append(onlyA, k)
			}
		}
		for _, k := range b.Keys {
			if _, ok := ia[k]; !ok {
				onlyB = append(onlyB, k)
			}
		}
		if len(onlyA) > 0 {
			*out = append(*out, fmt.Sprintf("%s: Keys only in express: %s", path, strings.Join(onlyA, ",")))
		}
		if len(onlyB) > 0 {
			*out = append(*out, fmt.Sprintf("%s: Keys only in go: %s", path, strings.Join(onlyB, ",")))
		}
		if len(onlyA) == 0 && len(onlyB) == 0 && strings.Join(a.Keys, ",") != strings.Join(b.Keys, ",") {
			*out = append(*out, fmt.Sprintf("%s: key order express [%s] go [%s]", path, strings.Join(a.Keys, ","), strings.Join(b.Keys, ",")))
		}
		for i, k := range a.Keys {
			if j, ok := ib[k]; ok {
				diffNode(path+"."+k, a.Vals[i], b.Vals[j], out)
			}
		}
	}
}

func index(Keys []string) map[string]int {
	m := make(map[string]int, len(Keys))
	for i, k := range Keys {
		m[k] = i
	}
	return m
}
