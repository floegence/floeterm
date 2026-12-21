package terminal

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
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

func TestCooperativeInputBoundaries(t *testing.T) {
	store := NewPresentationStore(1)
	actor, _ := NewSessionActor(&fakeSemanticEngine{}, 80, 24, store)
	nonce := strings.Repeat("a", 64)
	s := &Session{config: newSessionConfig(ManagerConfig{Logger: NopLogger{}}), isActive: true, PTY: &os.File{}, semanticActor: actor, presentationStore: store, executionContext: newLocalExecutionContext("/"), shellLifecycleAuthState: shellLifecycleAuthAuthenticated, shellLifecycleNonce: nonce, writePTY: func(data []byte) (int, error) { return len(data), nil }}
	if err := actor.PublishInitialPresentation(); err != nil {
		t.Fatal(err)
	}
	if err := s.AttachSemanticView("v", "local", 1); err != nil {
		t.Fatal(err)
	}
	control := s.EnsureSemanticController("v", "local", 1)
	app := s.ToSessionInfo().ExecutionContext.Application
	owner, err := s.ReserveCooperativeInput(app, &control)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReserveInput(); err != ErrInputReserved {
		t.Fatal(err)
	}
	if err = s.BeginComposition("v", "local", 2); err != ErrControllerTransport {
		t.Fatal(err)
	}
	old, _ := owner.State()
	if err = s.BeginComposition("v", "local", 1); err != nil {
		t.Fatal(err)
	}
	select {
	case <-old.Changed:
	default:
		t.Fatal("composition did not invalidate input")
	}
	preedit, _ := owner.State()
	key := SemanticInput{Kind: "key", Action: "press", Code: "Enter", Text: "\r"}
	if err = owner.Send(t.Context(), 1, old.Revision, key, false); err != ErrUserInputActive {
		t.Fatal(err)
	}
	human := func(input SemanticInput) {
		t.Helper()
		if err := s.InteractSemantic("v", "local", 1, control.Epoch, input); err != nil {
			t.Fatal(err)
		}
	}
	human(SemanticInput{Kind: "paste", Data: []byte("a\nb\n")})
	if err = owner.Continue(preedit.Revision, control); err != ErrPresentationChanged {
		t.Fatal(err)
	}
	prompt := []byte("\x1b]633;P;FloetermLifecycle=v1;nonce=" + nonce + ";event=prompt_ready\x07")
	s.checkShellIntegrationChange(prompt)
	if state, err := owner.State(); err != nil || !state.Protected {
		t.Fatal("paste auto-submitted")
	}
	human(key)
	s.checkShellIntegrationChange([]byte("\x1b]133;A\x07"))
	if state, err := owner.State(); err != nil || !state.Protected {
		t.Fatal("unauthenticated prompt released protection")
	}
	human(SemanticInput{Kind: "text", Text: "new edit"})
	s.checkShellIntegrationChange(prompt)
	if state, err := owner.State(); err != nil || !state.Protected {
		t.Fatal("late prompt released a newer edit")
	}
	human(key)
	s.checkShellIntegrationChange(prompt)
	fresh, err := owner.State()
	if err != nil || fresh.Protected {
		t.Fatal(fresh, err)
	}
	if err = owner.Send(t.Context(), 1, old.Revision, key, false); err != ErrPresentationChanged {
		t.Fatal(err)
	}
	if err = owner.Send(t.Context(), 1, fresh.Revision, key, false); err != nil {
		t.Fatal(err)
	}
	s.executionContext.Application = TerminalApplicationInfo{Kind: TerminalApplicationInteractiveApp, Identity: "new"}
	if err = owner.Send(t.Context(), 1, fresh.Revision, key, false); err != ErrPresentationChanged {
		t.Fatal(err)
	}
	owner.Release()
	if err = owner.Send(t.Context(), 1, fresh.Revision, key, false); err != ErrInputReserved {
		t.Fatal(err)
	}
}
