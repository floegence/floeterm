package terminal

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	ErrInputReserved       = errors.New("terminal input ownership changed or unavailable")
	ErrPresentationChanged = errors.New("terminal presentation has changed")
	ErrInputUncertain      = errors.New("terminal input may have been partially delivered")
)

// InputReservation grants one external writer input without registering a view or changing geometry.
// A released reservation can never become current again.
type InputReservation struct {
	session *Session
	shared  bool
}

// ShareInput admits one revocable writer alongside authorized attached views.
// A write uses current terminal modes even if output or human input advanced.
func (s *Session) ShareInput() (*InputReservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.reserveInputLocked()
	if err == nil {
		r.shared = true
	}
	return r, err
}

func (s *Session) ReserveInput() (*InputReservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reserveInputLocked()
}

// ReserveInputFrom transfers input only if the expected controller (including
// attachment, transport generation and epoch) and application are still current.
// A session with no attached controller must match its detached epoch as well.
func (s *Session) ReserveInputFrom(expected ControllerState, app TerminalApplicationInfo) (*InputReservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.controllerState != expected {
		return nil, ErrControllerEpoch
	}
	if normalizeExecutionContextInfo(s.executionContext).Application != app {
		return nil, ErrPresentationChanged
	}
	return s.reserveInputLocked()
}

func (s *Session) reserveInputLocked() (*InputReservation, error) {
	if s.closed || !s.isActive || s.semanticActor == nil || s.PTY == nil {
		return nil, errSessionClosed
	}
	if s.inputOwner != nil {
		return nil, ErrInputReserved
	}
	s.inputOwner = &InputReservation{session: s}
	return s.inputOwner, nil
}

func (r *InputReservation) Release() {
	if r == nil || r.session == nil {
		return
	}
	s := r.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inputOwner == r {
		s.inputOwner = nil
	}
}

// Send encodes one intent (and optionally Enter after text) under the PTY lock.
// Exclusive writers require the exact frame. ErrInputUncertain must never trigger automatic replay.
func (r *InputReservation) Send(ctx context.Context, sequence uint64, input SemanticInput, submit bool) error {
	if r == nil || r.session == nil {
		return ErrInputReserved
	}
	if submit && input.Kind != "text" {
		return errors.New("only text can be submitted")
	}
	if err := validateSemanticInput(input); err != nil {
		return err
	}
	s := r.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inputOwner != r {
		return ErrInputReserved
	}
	a := s.semanticActor
	if s.closed || !s.isActive || s.PTY == nil || a == nil {
		return errSessionClosed
	}
	// PTY output can already have advanced the actor before Session is notified.
	a.mu.Lock()
	defer a.mu.Unlock()
	if sequence == 0 || sequence > a.sequence || (!r.shared && sequence != a.sequence) {
		return ErrPresentationChanged
	}
	data, err := a.engine.EncodeInput(input)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return errors.New("terminal encoded no input")
	}
	if submit {
		enter, err := a.engine.EncodeInput(SemanticInput{Kind: "key", Code: "Enter", Action: "press"})
		if err != nil {
			return err
		}
		if len(enter) == 0 {
			return errors.New("terminal encoded no Enter")
		}
		data = append(data, enter...)
	}
	write := s.writePTY
	if write == nil {
		write = s.PTY.Write
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := writeTerminalInput(write, data); err != nil {
		return fmt.Errorf("%w: %w", ErrInputUncertain, err)
	}
	s.LastActive = time.Now()
	return nil
}

// HistoryRows captures a bounded window at an absolute retained offset of a
// specific presentation. It creates no attachment, history cursor or controller.
func (s *Session) HistoryRows(sequence uint64, offset, count int) (SemanticFrame, error) {
	if offset < 0 || count < 1 || count > MaxSemanticHistoryRows {
		return SemanticFrame{}, ErrSemanticHistoryAnchor
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	a := s.semanticActor
	if s.closed || a == nil {
		return SemanticFrame{}, errSessionClosed
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if sequence == 0 || sequence != a.sequence {
		return SemanticFrame{}, ErrPresentationChanged
	}
	engine, ok := a.engine.(SemanticHistoryEngine)
	if !ok || offset > a.historyTotalRows-count {
		return SemanticFrame{}, ErrSemanticHistoryAnchor
	}
	anchor, err := engine.TrackHistoryCell(0, offset)
	if err != nil {
		return SemanticFrame{}, err
	}
	defer anchor.Close()
	frame, status, err := engine.ReadHistory(anchor, count)
	if err != nil {
		return SemanticFrame{}, err
	}
	if status != AnchorValid || len(frame.Rows) != count || frame.Width != a.geometry.Cols {
		return SemanticFrame{}, ErrSemanticHistoryAnchor
	}
	return frame, nil
}
