package areas

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
)

// checkShape is the encoding/json check ADR-0004 §6 asks for before any
// GeoJSON reaches PostGIS: a Polygon or MultiPolygon whose rings are closed,
// have at least four positions, and whose positions are finite [lng, lat]
// pairs in range. It returns the GeoJSON re-encoded with only "type" and
// "coordinates" (foreign members dropped), or a reason for the admin.
// Validity (self-intersection, holes outside shells) is PostGIS's verdict.
func checkShape(raw json.RawMessage) ([]byte, string) {
	var g struct {
		Type        string          `json:"type"`
		Coordinates json.RawMessage `json:"coordinates"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&g); err != nil {
		return nil, "boundary must be a GeoJSON object"
	}
	var polys [][][][]float64
	switch g.Type {
	case "Polygon":
		var p [][][]float64
		if err := json.Unmarshal(g.Coordinates, &p); err != nil {
			return nil, "Polygon coordinates must be an array of rings of [longitude, latitude] positions"
		}
		polys = [][][][]float64{p}
	case "MultiPolygon":
		if err := json.Unmarshal(g.Coordinates, &polys); err != nil {
			return nil, "MultiPolygon coordinates must be an array of polygons"
		}
	default:
		return nil, "boundary type must be Polygon or MultiPolygon"
	}
	if len(polys) == 0 {
		return nil, "boundary has no polygon"
	}
	for pi, p := range polys {
		if len(p) == 0 {
			return nil, fmt.Sprintf("polygon %d has no ring", pi+1)
		}
		for ri, ring := range p {
			if len(ring) < 4 {
				return nil, fmt.Sprintf("polygon %d ring %d needs at least 4 positions (a closed triangle)", pi+1, ri+1)
			}
			for _, pos := range ring {
				if len(pos) < 2 || len(pos) > 3 {
					return nil, "each position must be [longitude, latitude]"
				}
				lng, lat := pos[0], pos[1]
				if math.IsNaN(lng) || math.IsNaN(lat) || lng < -180 || lng > 180 || lat < -90 || lat > 90 {
					return nil, "positions must be [longitude, latitude] within ±180, ±90"
				}
			}
			first, last := ring[0], ring[len(ring)-1]
			if first[0] != last[0] || first[1] != last[1] {
				return nil, fmt.Sprintf("polygon %d ring %d is not closed (first and last positions differ)", pi+1, ri+1)
			}
		}
	}
	out, err := json.Marshal(struct {
		Type        string          `json:"type"`
		Coordinates json.RawMessage `json:"coordinates"`
	}{g.Type, compact(g.Coordinates)})
	if err != nil {
		return nil, "boundary could not be encoded"
	}
	return out, ""
}

func compact(b json.RawMessage) json.RawMessage {
	var buf bytes.Buffer
	if json.Compact(&buf, b) != nil {
		return b
	}
	return buf.Bytes()
}
