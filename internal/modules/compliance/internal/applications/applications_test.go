package applications

import (
	"slices"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/state"
)

func TestUnforeseen(t *testing.T) {
	item := func(id, standing string) state.Item {
		return state.Item{Item: rules.Item{Requirement: rules.Requirement{DocumentTypeID: id, Name: id}, Standing: standing}}
	}
	asked := []rules.Requirement{{DocumentTypeID: "licence", Required: true}, {DocumentTypeID: "note"}}
	got := unforeseen([]state.Item{item("licence", rules.Missing), item("note", rules.Missing), item("permit", rules.Missing)}, asked)
	if !slices.Equal(got, []string{"note", "permit"}) {
		t.Errorf("%v: what was asked for is no surprise, what was optional or absent is", got)
	}
	if got := unforeseen([]state.Item{item("licence", rules.ExpiryMissing)}, asked); len(got) != 1 {
		t.Errorf("%v: its expiry date was never asked for", got)
	}
}
