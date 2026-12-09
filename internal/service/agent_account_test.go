package service

import (
	"context"
	"errors"
	"testing"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
)

func TestRejectAgentAccount(t *testing.T) {
	if err := rejectAgentAccount(nil); err != nil {
		t.Fatalf("nil: %v", err)
	}
	if err := rejectAgentAccount(&model.User{Kind: model.UserKindHuman, Role: "admin"}); err != nil {
		t.Fatalf("human: %v", err)
	}
	err := rejectAgentAccount(&model.User{Kind: model.UserKindAgent, Role: "admin"})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("agent: %v", err)
	}
}

func TestIssueTokenPairRefusesAgents(t *testing.T) {
	_, err := (&AuthService{}).issueTokenPair(context.Background(), &model.User{
		ID:    uuid.New(),
		OrgID: uuid.New(),
		Kind:  model.UserKindAgent,
		Role:  "admin",
	}, uuid.Nil)
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("got %v, want ErrInvalidInput", err)
	}
}
