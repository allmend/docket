package service

import (
	"context"
	"errors"
	"testing"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
)

func TestUserKindHelpers(t *testing.T) {
	human := &model.User{Kind: model.UserKindHuman}
	agent := &model.User{Kind: model.UserKindAgent}
	legacy := &model.User{Kind: ""}

	if !human.IsHuman() || human.IsAgent() {
		t.Fatal("human flags")
	}
	if !agent.IsAgent() || agent.IsHuman() {
		t.Fatal("agent flags")
	}
	if !legacy.IsHuman() {
		t.Fatal("empty kind should count as human")
	}
	var nobody *model.User
	if nobody.IsAgent() || nobody.IsHuman() {
		t.Fatal("nil user is neither")
	}
}

func TestWithUserKindContext(t *testing.T) {
	orgID := uuid.New()
	userID := uuid.New()
	ctx := WithUserKind(WithIdentity(context.Background(), orgID, userID, "member"), model.UserKindAgent)
	if !IsAgentFromContext(ctx) {
		t.Fatal("expected agent from context")
	}
	if UserKindFromContext(ctx) != model.UserKindAgent {
		t.Fatalf("kind=%q", UserKindFromContext(ctx))
	}
	if IsAgentFromContext(context.Background()) || UserKindFromContext(context.Background()) != model.UserKindHuman {
		t.Fatal("missing kind should count as human")
	}
}

func TestCreateAgentRequiresName(t *testing.T) {
	svc := &TokenService{}
	_, _, _, err := svc.CreateAgent(context.Background(), uuid.New(), "  ", "Bot")
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("blank username: %v", err)
	}
	_, _, _, err = svc.CreateAgent(context.Background(), uuid.New(), "bot", " ")
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("blank name: %v", err)
	}
}
