package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// jsonDiff says WHERE two bodies differ (path, kind, key order, lengths)
// without printing a string value: bodies hold names and emails. Numbers and
// booleans are shown; they are not personal.
func jsonDiff(a, b []byte) []string {
	x, errA := parseOrdered(a)
	y, errB := parseOrdered(b)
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

type jnode struct {
	kind string // object array string number bool null
	keys []string
	vals []*jnode
	lit  string
}

func parseOrdered(b []byte) (*jnode, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	return readNode(dec)
}

func readNode(dec *json.Decoder) (*jnode, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch v := t.(type) {
	case json.Delim:
		n := &jnode{kind: "array"}
		if v == '{' {
			n.kind = "object"
		}
		for dec.More() {
			if n.kind == "object" {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				n.keys = append(n.keys, k.(string))
			}
			c, err := readNode(dec)
			if err != nil {
				return nil, err
			}
			n.vals = append(n.vals, c)
		}
		_, err := dec.Token()
		return n, err
	case string:
		return &jnode{kind: "string", lit: v}, nil
	case json.Number:
		return &jnode{kind: "number", lit: v.String()}, nil
	case bool:
		return &jnode{kind: "bool", lit: fmt.Sprint(v)}, nil
	default:
		return &jnode{kind: "null"}, nil
	}
}

func diffNode(path string, a, b *jnode, out *[]string) {
	if len(*out) >= 8 {
		return
	}
	if a.kind != b.kind {
		*out = append(*out, fmt.Sprintf("%s: %s vs %s", path, a.kind, b.kind))
		return
	}
	switch a.kind {
	case "string":
		if a.lit != b.lit {
			*out = append(*out, fmt.Sprintf("%s: string differs (length %d vs %d)", path, len(a.lit), len(b.lit)))
		}
	case "number", "bool":
		if a.lit != b.lit {
			*out = append(*out, fmt.Sprintf("%s: %s vs %s", path, a.lit, b.lit))
		}
	case "array":
		if len(a.vals) != len(b.vals) {
			*out = append(*out, fmt.Sprintf("%s: length %d vs %d", path, len(a.vals), len(b.vals)))
		}
		for i := 0; i < len(a.vals) && i < len(b.vals); i++ {
			diffNode(fmt.Sprintf("%s[%d]", path, i), a.vals[i], b.vals[i], out)
		}
	case "object":
		ia, ib := index(a.keys), index(b.keys)
		var onlyA, onlyB []string
		for _, k := range a.keys {
			if _, ok := ib[k]; !ok {
				onlyA = append(onlyA, k)
			}
		}
		for _, k := range b.keys {
			if _, ok := ia[k]; !ok {
				onlyB = append(onlyB, k)
			}
		}
		if len(onlyA) > 0 {
			*out = append(*out, fmt.Sprintf("%s: keys only in express: %s", path, strings.Join(onlyA, ",")))
		}
		if len(onlyB) > 0 {
			*out = append(*out, fmt.Sprintf("%s: keys only in go: %s", path, strings.Join(onlyB, ",")))
		}
		if len(onlyA) == 0 && len(onlyB) == 0 && strings.Join(a.keys, ",") != strings.Join(b.keys, ",") {
			*out = append(*out, fmt.Sprintf("%s: key order express [%s] go [%s]", path, strings.Join(a.keys, ","), strings.Join(b.keys, ",")))
		}
		for i, k := range a.keys {
			if j, ok := ib[k]; ok {
				diffNode(path+"."+k, a.vals[i], b.vals[j], out)
			}
		}
	}
}

func index(keys []string) map[string]int {
	m := make(map[string]int, len(keys))
	for i, k := range keys {
		m[k] = i
	}
	return m
}
