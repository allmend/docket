package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
)

func TestParseAgentRun(t *testing.T) {
	org, ticket, agent := uuid.New(), uuid.New(), uuid.New()
	if _, err := ParseAgentRun(org, ticket, agent, AgentRunInput{}); err == nil {
		t.Fatal("empty input should fail")
	}

	neg := -1
	if _, err := ParseAgentRun(org, ticket, agent, AgentRunInput{WallMs: &neg}); err == nil {
		t.Fatal("negative wall_ms should fail")
	}

	tok := 12
	run, err := ParseAgentRun(org, ticket, agent, AgentRunInput{Model: " gpt-4.1 ", PromptTokens: &tok, TaskKind: "Code Change!"})
	if err != nil {
		t.Fatal(err)
	}
	if run.Model != "gpt-4.1" {
		t.Fatalf("model=%q", run.Model)
	}
	if run.TaskKind != "codechange" {
		t.Fatalf("task_kind=%q", run.TaskKind)
	}
	if run.TotalTokens == nil || *run.TotalTokens != 12 {
		t.Fatalf("total=%v", run.TotalTokens)
	}

	long := strings.Repeat("m", 200)
	truncated, err := ParseAgentRun(org, ticket, agent, AgentRunInput{Model: long, Summary: strings.Repeat("s", 600), ExternalID: strings.Repeat("e", 200)})
	if err != nil {
		t.Fatal(err)
	}
	if len(truncated.Model) != 128 || len(truncated.Summary) != 500 || len(truncated.ExternalID) != 128 {
		t.Fatalf("truncated=%d %d %d", len(truncated.Model), len(truncated.Summary), len(truncated.ExternalID))
	}

	negPrompt := -3
	if _, err := ParseAgentRun(org, ticket, agent, AgentRunInput{PromptTokens: &negPrompt}); err == nil {
		t.Fatal("negative prompt_tokens should fail")
	}
	cid := uuid.New()
	if _, err := ParseAgentRun(org, ticket, agent, AgentRunInput{CommentID: &cid}); err == nil {
		t.Fatal("comment id alone is not a run report")
	}
}

func TestCreateAgentRunRejectsHumans(t *testing.T) {
	svc := &CommentService{}
	ctx := WithUserKind(context.Background(), model.UserKindHuman)
	_, err := svc.CreateAgentRun(ctx, uuid.New(), uuid.New(), uuid.New(), AgentRunInput{Model: "gemma"})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("err=%v", err)
	}
}

func TestAttachRunsKeepsNewestPerComment(t *testing.T) {
	cid := uuid.New()
	comments := []model.Comment{{ID: cid, Body: "done"}}
	first, second := "first", "second"
	runs := []model.AgentRun{
		{CommentID: &cid, Model: first},
		{CommentID: &cid, Model: second},
		{Model: "unlinked"},
	}
	AttachRunsToComments(comments, runs)
	if comments[0].Run == nil || comments[0].Run.Model != second {
		t.Fatalf("run=%+v", comments[0].Run)
	}
	AttachRunsToComments(nil, runs)
	AttachRunsToComments(comments, nil)
}

func TestAgentRunInputHasAny(t *testing.T) {
	var empty AgentRunInput
	if empty.HasAny() {
		t.Fatal("empty")
	}
	in := AgentRunInput{Model: "x"}
	if !in.HasAny() {
		t.Fatal("model should count")
	}
	var nilIn *AgentRunInput
	if nilIn.HasAny() {
		t.Fatal("nil")
	}
}
