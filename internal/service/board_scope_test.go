package service

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestRequireBoard(t *testing.T) {
	board := uuid.New()
	if err := requireBoard(board, board); err != nil {
		t.Fatalf("same board: %v", err)
	}
	if err := requireBoard(board, uuid.New()); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("other board: %v", err)
	}
	if err := requireBoard(board, uuid.Nil); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("missing board: %v", err)
	}
}
