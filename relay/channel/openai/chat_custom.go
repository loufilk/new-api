package openai

import (
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
)

// Chat sends a name once, then input deltas. Keep simultaneous choices and
// their tool indices distinct, including a provider reusing an index after
// an explicit ID change. Repeated input fragments are real deltas.
type chatCustomCalls struct {
	byIndex map[[2]int]*chatCustomCall
	byID    map[chatCustomID]*chatCustomCall
	order   []*chatCustomCall
}

type chatCustomID struct {
	choice int
	id     string
}

type chatCustomCall struct {
	id, name string
	input    strings.Builder
}

func (calls *chatCustomCalls) observe(choice, index int, id string, custom *dto.CustomToolCallResponse) {
	if custom == nil {
		return
	}
	if calls.byIndex == nil {
		calls.byIndex = make(map[[2]int]*chatCustomCall)
		calls.byID = make(map[chatCustomID]*chatCustomCall)
	}
	key := [2]int{choice, index}
	keyID := chatCustomID{choice, id}
	call := calls.byID[keyID]
	if call == nil {
		call = calls.byIndex[key]
		if call != nil && id != "" && call.id != "" && call.id != id {
			call = nil
		}
	}
	if call == nil {
		call = &chatCustomCall{}
		calls.order = append(calls.order, call)
	}
	calls.byIndex[key] = call
	if id != "" {
		call.id = id
		calls.byID[keyID] = call
	}
	if name := strings.TrimSpace(custom.Name); name != "" {
		call.name = name
	}
	call.input.WriteString(custom.Input)
}

func (calls *chatCustomCalls) text() string {
	var text strings.Builder
	for _, call := range calls.order {
		text.WriteString(call.name)
		text.WriteString(call.input.String())
	}
	return text.String()
}
