package terminal

import (
	"context"
	"errors"
)

var ErrUserInputActive = errors.New("terminal user input is protected")

// UserInputState describes activity, never keystrokes. Revision advances even
// when echo is off. Changed closes on the next change or release.
type UserInputState struct {
	Revision  uint64
	Protected bool
	Changed   <-chan struct{}
}

type userInputState struct {
	revision             uint64
	protected, submitted bool
	changed              chan struct{}
}

func (s *Session) inputChangedLocked() {
	u := &s.userInput
	u.revision++
	if u.changed != nil {
		close(u.changed)
		u.changed = nil
	}
}

// Track edits across grants. No idle timer, repaint or untrusted OSC may
// terminate an edit. Pasting a newline is not a submission boundary.
func (s *Session) recordUserInputLocked(input SemanticInput, delivered bool) {
	u := &s.userInput
	u.protected = true
	u.submitted = delivered && userSubmission(input)
	s.inputChangedLocked()
}

func userSubmission(input SemanticInput) bool {
	switch input.Kind {
	case "bytes":
		return len(input.Data) == 1 && (input.Data[0] == '\r' || input.Data[0] == 3)
	case "key":
		if input.Action == "release" {
			return false
		}
		mods := input.Modifiers & ^(SemanticModifierCapsLock | SemanticModifierNumLock)
		return (mods == 0 && (input.Code == "Enter" || input.Code == "NumpadEnter")) || (mods == SemanticModifierControl && input.Code == "KeyC")
	default:
		return false
	}
}

func (s *Session) releaseUserInputLocked() {
	s.userInput.protected = false
	s.userInput.submitted = false
	s.inputChangedLocked()
}

// BeginComposition protects preedit without sending its contents to the PTY.
// Actual text follows on the same ordered input stream. A cancellation is not
// evidence that the shell's line buffer was empty.
func (s *Session) BeginComposition(id, principal string, generation uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.semanticInteractionStateLocked(id, principal, generation); err != nil {
		return err
	}
	s.recordUserInputLocked(SemanticInput{}, false)
	return nil
}

// CooperativeInput is the single external writer alongside ordinary attached
// views. Acquiring it never changes controller identity, focus or geometry.
type CooperativeInput struct {
	reservation *InputReservation
	app         TerminalApplicationInfo
}

// ReserveCooperativeInput checks the application and, when supplied, the
// controller of an explicit handoff under the same lock as PTY admission.
func (s *Session) ReserveCooperativeInput(app TerminalApplicationInfo, expected *ControllerState) (*CooperativeInput, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if expected != nil && s.controllerState != *expected {
		return nil, ErrControllerEpoch
	}
	if normalizeExecutionContextInfo(s.executionContext).Application != app {
		return nil, ErrPresentationChanged
	}
	r, err := s.reserveInputLocked()
	if err != nil {
		return nil, err
	}
	r.cooperative = true
	return &CooperativeInput{reservation: r, app: app}, nil
}

func (c *CooperativeInput) Release() { c.reservation.Release() }

func (c *CooperativeInput) State() (UserInputState, error) {
	s := c.reservation.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inputOwner != c.reservation || s.closed || !s.isActive {
		return UserInputState{}, ErrInputReserved
	}
	if normalizeExecutionContextInfo(s.executionContext).Application != c.app {
		return UserInputState{}, ErrPresentationChanged
	}
	u := &s.userInput
	if u.changed == nil {
		u.changed = make(chan struct{})
	}
	return UserInputState{Revision: u.revision, Protected: u.protected, Changed: u.changed}, nil
}

// Continue is an explicit user decision for a program without a confirmed
// prompt. Never let a delayed decision clear a newer edit or controller.
func (c *CooperativeInput) Continue(revision uint64, expected ControllerState) error {
	s := c.reservation.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inputOwner != c.reservation || s.closed || !s.isActive {
		return ErrInputReserved
	}
	if s.controllerState != expected {
		return ErrControllerEpoch
	}
	if s.userInput.revision != revision || !s.userInput.protected || normalizeExecutionContextInfo(s.executionContext).Application != c.app {
		return ErrPresentationChanged
	}
	s.releaseUserInputLocked()
	return nil
}

// Send atomically checks both the observed frame and the independent edit
// revision, including edits with no visible output. Never retry uncertain writes.
func (c *CooperativeInput) Send(ctx context.Context, sequence, revision uint64, input SemanticInput, submit bool) error {
	return c.reservation.send(ctx, sequence, input, submit, func(s *Session) error {
		if s.userInput.protected {
			return ErrUserInputActive
		}
		if s.userInput.revision != revision || normalizeExecutionContextInfo(s.executionContext).Application != c.app {
			return ErrPresentationChanged
		}
		return nil
	})
}
