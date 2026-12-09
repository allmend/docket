package model

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAgentRunMetaLine(t *testing.T) {
	tok := 1600
	wall := 3400
	add, rem, files := 42, 7, 3
	r := &AgentRun{
		Model:        "gpt-4.1",
		TotalTokens:  &tok,
		WallMs:       &wall,
		TaskKind:     "code",
		DiffAdded:    &add,
		DiffRemoved:  &rem,
		FilesChanged: &files,
	}
	if !r.IsCodeRelated() || !r.HasDiff() {
		t.Fatal("expected code-related diff run")
	}
	got := r.MetaLine()
	want := "gpt-4.1 · 1.6k tok · 3.4s · +42 −7 · 3 files"
	if got != want {
		t.Fatalf("MetaLine=%q want %q", got, want)
	}
}

func TestAgentRunCodeRelatedWithoutKind(t *testing.T) {
	add := 1
	r := &AgentRun{DiffAdded: &add}
	if !r.IsCodeRelated() {
		t.Fatal("diff alone should mark code-related")
	}
}

func TestAgentRunTokenTotalSumsParts(t *testing.T) {
	p, c := 10, 5
	r := &AgentRun{PromptTokens: &p, CompletionTokens: &c}
	got := r.TokenTotal()
	if got == nil || *got != 15 {
		t.Fatalf("TokenTotal=%v", got)
	}
	var none *AgentRun
	if none.TokenTotal() != nil || none.IsCodeRelated() || none.MetaLine() != "" || none.TokensLine() != "" || none.WallLine() != "" {
		t.Fatal("nil run should be empty")
	}
}

func TestAgentRunDisplayLines(t *testing.T) {
	tok, wall, files := 999, 400, 1
	small := &AgentRun{TotalTokens: &tok, WallMs: &wall, FilesChanged: &files}
	if small.TokensLine() != "999 tok" || small.WallLine() != "400ms" {
		t.Fatalf("small lines: %q %q", small.TokensLine(), small.WallLine())
	}
	if small.DiffLine() != "+0 −0 · 1 files" {
		t.Fatalf("DiffLine=%q", small.DiffLine())
	}

	bigTok, longWall := 1500, 125000
	big := &AgentRun{TotalTokens: &bigTok, WallMs: &longWall, TaskKind: "review"}
	if big.TokensLine() != "1.5k tok" || big.WallLine() != "2m05s" {
		t.Fatalf("big lines: %q %q", big.TokensLine(), big.WallLine())
	}
	if big.MetaLine() != "1.5k tok · 2m05s · review" {
		t.Fatalf("MetaLine=%q", big.MetaLine())
	}

	huge := int(250_000)
	stats := AgentRunStats{TotalTokens: int64(huge), WallMs: 1500}
	if stats.TokensDisplay() != "250k" || stats.WallDisplay() != "1.5s" {
		t.Fatalf("stats display %q %q", stats.TokensDisplay(), stats.WallDisplay())
	}
	var nilRun *AgentRun
	if (&AgentRun{DiffAdded: &files}).AddedOrZero() != 1 || (&AgentRun{}).RemovedOrZero() != 0 || nilRun.FilesOrZero() != 0 {
		t.Fatal("zero helpers")
	}
}

func TestMergeActivityWithRuns(t *testing.T) {
	base := time.Date(2026, 7, 21, 9, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return base.Add(time.Duration(min) * time.Minute) }
	cid := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	comments := []Comment{{ID: cid, Body: "done", CreatedAt: at(10)}}
	linked := AgentRun{CommentID: &cid, Model: "linked", CreatedAt: at(10)}
	unlinked := AgentRun{Model: "solo", CreatedAt: at(15)}
	got := MergeActivityWithRuns(nil, comments, []AgentRun{linked, unlinked})
	if len(got) != 2 {
		t.Fatalf("len=%d want 2 (comment + unlinked run)", len(got))
	}
	if got[0].Comment == nil || got[1].Run == nil || got[1].Run.Model != "solo" {
		t.Fatalf("unexpected items: %+v %+v", got[0], got[1])
	}
}

func TestMergeActivityDropsCommentHistoryAndLinkedRuns(t *testing.T) {
	at := time.Date(2026, 7, 21, 9, 0, 0, 0, time.UTC)
	cid := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	history := []HistoryEntry{
		{Field: "comment", CreatedAt: at},
		{Field: "title", NewValue: "renamed", CreatedAt: at},
	}
	comments := []Comment{{ID: cid, Body: "note", CreatedAt: at}}
	linked := AgentRun{CommentID: &cid, Model: "linked", CreatedAt: at.Add(time.Minute)}
	got := MergeActivityWithRuns(history, comments, []AgentRun{linked})
	if len(got) != 2 {
		t.Fatalf("len=%d want history title + comment", len(got))
	}
	if got[0].History == nil || got[0].History.Field != "title" || got[1].Comment == nil {
		t.Fatalf("order=%+v %+v", got[0], got[1])
	}
}
