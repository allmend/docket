package api

import (
	"testing"

	"github.com/allmend/docket/internal/model"
)

func TestAgentFieldsFromHistory(t *testing.T) {
	history := []model.HistoryEntry{
		{Field: "title", ActorIsAgent: false},
		{Field: "title", ActorIsAgent: true},
		{Field: "priority", ActorIsAgent: false},
		{Field: "column", ActorIsAgent: true},
	}
	got := agentFieldsFromHistory(history)
	if !got["title"] {
		t.Fatal("latest title change is agent")
	}
	if got["priority"] {
		t.Fatal("priority last changed by human")
	}
	if !got["column"] {
		t.Fatal("column changed by agent")
	}
	if len(agentFieldsFromHistory(nil)) != 0 {
		t.Fatal("empty history")
	}
}
