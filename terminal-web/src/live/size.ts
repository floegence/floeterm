/** Inclusive live PTY bounds. Presentation and history frames have their own limits. */
export const TERMINAL_SIZE_LIMITS = Object.freeze({ minCols: 20, minRows: 5, maxCols: 500, maxRows: 200 });

export class TerminalSizeError extends RangeError {
  constructor(readonly cols: number, readonly rows: number) {
    super('Invalid terminal size: ' + cols + 'x' + rows);
    this.name = 'TerminalSizeError';
  }
}

const { minCols, minRows, maxCols, maxRows } = TERMINAL_SIZE_LIMITS;

/** Project a measured viewport in character cells onto the supported PTY grid. */
export function clampTerminalSize(cols: number, rows: number) {
  if (!Number.isFinite(cols) || !Number.isFinite(rows)) throw new TerminalSizeError(cols, rows);
  return {
    cols: Math.max(minCols, Math.min(maxCols, Math.floor(cols))),
    rows: Math.max(minRows, Math.min(maxRows, Math.floor(rows))),
  };
}

export function assertTerminalSize(cols: number, rows: number): void {
  if (!Number.isInteger(cols) || !Number.isInteger(rows) || cols < minCols || rows < minRows || cols > maxCols || rows > maxRows) {
    throw new TerminalSizeError(cols, rows);
  }
}
