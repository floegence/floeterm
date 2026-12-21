package terminal

import "testing"

func TestGetMinimumTerminalSize_ClampsToMax(t *testing.T) {
	s := &Session{
		connections: map[string]*ConnectionInfo{
			"c1": {ConnID: "c1", Cols: 10000, Rows: 10000},
		},
	}

	cols, rows := s.getMinimumTerminalSize()
	if cols != MaxTerminalCols || rows != MaxTerminalRows {
		t.Fatalf("expected clamped size %dx%d, got %dx%d", MaxTerminalCols, MaxTerminalRows, cols, rows)
	}
}

func TestValidateTerminalSize_RejectsOutOfRange(t *testing.T) {
	if err := ValidateTerminalSize(0, 24); err == nil {
		t.Fatalf("expected error for cols=0")
	}
	if err := ValidateTerminalSize(80, 0); err == nil {
		t.Fatalf("expected error for rows=0")
	}
	if err := ValidateTerminalSize(MaxTerminalCols+1, 24); err == nil {
		t.Fatalf("expected error for oversized cols")
	}
	if err := ValidateTerminalSize(80, MaxTerminalRows+1); err == nil {
		t.Fatalf("expected error for oversized rows")
	}
}
