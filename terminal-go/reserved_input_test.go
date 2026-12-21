package terminal

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
)

func TestReservedInput(t *testing.T) {
	store := NewPresentationStore(1)
	actor, _ := NewSessionActor(&fakeSemanticEngine{}, 80, 24, store)
	writes := 0
	s := &Session{config: newSessionConfig(ManagerConfig{Logger: NopLogger{}}), isActive: true, PTY: &os.File{}, presentationStore: store, semanticActor: actor, writePTY: func(b []byte) (int, error) { writes++; return len(b), nil }}
	if err := actor.PublishInitialPresentation(); err != nil {
		t.Fatal(err)
	}
	r, err := s.ReserveInput()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReserveInput(); !errors.Is(err, ErrInputReserved) {
		t.Fatal(err)
	}
	if err := s.WriteData("user"); !errors.Is(err, ErrInputReserved) {
		t.Fatal(err)
	}
	if err := s.AttachSemanticView("a", "local", 1); err != nil {
		t.Fatal(err)
	}
	if err := s.Interact("a", "local", 1, 0, []byte("user")); !errors.Is(err, ErrInputReserved) {
		t.Fatal(err)
	}
	intent := SemanticInput{Kind: "text", Text: "test"}
	if _, err := actor.ApplyPTYOutput([]byte("output")); err != nil {
		t.Fatal(err)
	}
	if err := r.Send(t.Context(), 1, intent, false); !errors.Is(err, ErrPresentationChanged) {
		t.Fatal(err)
	}
	if err := actor.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	if err := r.Send(t.Context(), 2, intent, false); !errors.Is(err, ErrPresentationChanged) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.Send(ctx, 3, intent, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	r.Release()
	r2, err := s.ReserveInput()
	if err != nil {
		t.Fatal(err)
	}
	r.Release()
	if err := r.Send(t.Context(), 3, intent, false); !errors.Is(err, ErrInputReserved) {
		t.Fatal(err)
	}
	if writes != 0 {
		t.Fatal(writes)
	}
	if err := r2.Send(t.Context(), 3, intent, false); err != nil || writes != 1 {
		t.Fatal(err, writes)
	}
	s.writePTY = func(b []byte) (int, error) { return 1, io.ErrClosedPipe }
	if err := r2.Send(t.Context(), 3, intent, false); !errors.Is(err, ErrInputUncertain) {
		t.Fatal(err)
	}
	r2.Release()
	if err := s.WriteData("human"); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
}

func TestConditionalReservation(t *testing.T) {
	s := &Session{isActive: true, PTY: &os.File{}, semanticActor: &SessionActor{}}
	prev := ControllerState{AttachmentID: "a", PrincipalID: "p", TransportGeneration: 1, Epoch: 1}
	s.controllerState = prev
	app := s.ToSessionInfo().ExecutionContext.Application
	next := ControllerState{AttachmentID: "b", PrincipalID: "p", TransportGeneration: 2, Epoch: 2}
	s.controllerState = next
	if _, err := s.ReserveInputFrom(prev, app); !errors.Is(err, ErrControllerEpoch) {
		t.Fatal(err)
	}
	if _, err := s.ReserveInputFrom(next, TerminalApplicationInfo{Identity: "old"}); !errors.Is(err, ErrPresentationChanged) {
		t.Fatal(err)
	}
	r, err := s.ReserveInputFrom(next, app)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	if _, err := s.ReserveInputFrom(next, app); !errors.Is(err, ErrInputReserved) {
		t.Fatal(err)
	}
}

func TestSharedInputLifetime(t *testing.T) {
	actor, _ := NewSessionActor(&fakeSemanticEngine{}, 80, 24, NewPresentationStore(1))
	if err := actor.PublishInitialPresentation(); err != nil {
		t.Fatal(err)
	}
	var writes []string
	s := &Session{isActive: true, PTY: &os.File{}, semanticActor: actor, writePTY: func(b []byte) (int, error) { writes = append(writes, string(b)); return len(b), nil }}
	r, err := s.ShareInput()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReserveInput(); err != ErrInputReserved {
		t.Fatal(err)
	}
	if err = s.WriteData("raw"); err != ErrInputReserved {
		t.Fatal(err)
	}
	if _, err = actor.ApplyPTYOutput([]byte("streaming")); err != nil {
		t.Fatal(err)
	}
	intent := SemanticInput{Kind: "text", Text: "test"}
	for _, seq := range []uint64{0, 3} {
		if err = r.Send(t.Context(), seq, intent, false); err != ErrPresentationChanged {
			t.Fatal(err)
		}
	}
	if err = r.Send(t.Context(), 1, intent, false); err != nil {
		t.Fatal(err)
	}
	r.Release()
	next, err := s.ShareInput()
	if err != nil {
		t.Fatal(err)
	}
	defer next.Release()
	if err = r.Send(t.Context(), 2, intent, false); err != ErrInputReserved || len(writes) != 1 {
		t.Fatalf("released writer: %v, writes: %q", err, writes)
	}
}
