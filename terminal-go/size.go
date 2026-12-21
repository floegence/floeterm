package terminal

import (
	"errors"
	"fmt"
)

// ErrInvalidTerminalSize identifies requests outside the inclusive live PTY bounds.
var ErrInvalidTerminalSize = errors.New("invalid terminal size")

const (
	MinTerminalCols = 20
	MinTerminalRows = 5
	MaxTerminalCols = 500
	MaxTerminalRows = 200
)

// ValidateTerminalSize checks the requested live grid before acquiring a controller.
func ValidateTerminalSize(cols, rows int) error {
	if cols < MinTerminalCols || cols > MaxTerminalCols {
		return fmt.Errorf("%w: cols=%d", ErrInvalidTerminalSize, cols)
	}
	if rows < MinTerminalRows || rows > MaxTerminalRows {
		return fmt.Errorf("%w: rows=%d", ErrInvalidTerminalSize, rows)
	}
	return nil
}

func clampTerminalSize(cols, rows int) (int, int) {
	if cols < MinTerminalCols {
		cols = MinTerminalCols
	}
	if rows < MinTerminalRows {
		rows = MinTerminalRows
	}
	if cols > MaxTerminalCols {
		cols = MaxTerminalCols
	}
	if rows > MaxTerminalRows {
		rows = MaxTerminalRows
	}
	return cols, rows
}
