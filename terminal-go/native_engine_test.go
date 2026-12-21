//go:build floeterm_native

package terminal

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestObserveProgramInNativePTY(t *testing.T) {
	manager := NewManager(ManagerConfig{Logger: NopLogger{}})
	session, err := manager.CreateProgramSession("observe", t.TempDir(), Program{Executable: "/bin/sh", Args: []string{"-c", `printf '\033]0;%s\007' "$LABEL"; read -r label; printf '\033]0;%s\007' "$label"; read -r stop`}, Env: []string{"LABEL=first"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.DeleteSession(session.ID) })
	if pid, _ := session.ProgramObservation(); pid != 0 {
		t.Fatal("inactive program has a PID")
	}
	if err := manager.ActivateSession(session.ID, 80, 24); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"first", "second"} {
		if want == "second" {
			if err := session.WriteDataWithSource([]byte("second\n"), ""); err != nil {
				t.Fatal(err)
			}
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			pid, title := session.ProgramObservation()
			if pid > 0 && title == want {
				session.publishPTYDisplayData([]byte("ordinary redraw"))
				if _, persisted := session.ProgramObservation(); persisted != want {
					t.Fatalf("redraw lost title %q: %q", want, persisted)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("got (%d, %q), want %q", pid, title, want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	session.publishPTYDisplayData([]byte("\x1b]2;\x07"))
	if _, cleared := session.ProgramObservation(); cleared != "" {
		t.Fatalf("explicitly cleared title: %q", cleared)
	}
	if err := session.WriteDataWithSource([]byte("exit\n"), ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-session.procWaitDone:
	case <-time.After(3 * time.Second):
		t.Fatal("program did not exit")
	}
	if pid, _ := session.ProgramObservation(); pid != 0 {
		t.Fatal("reaped process still observable")
	}
}

func TestRealNativePresentationOwnsKittyGraphicsInventory(t *testing.T) {
	engine, err := NewNativeSemanticEngine(8, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	if _, err := engine.ApplyOutput([]byte("\x1b_Ga=T,f=24,s=1,v=1,i=7,q=2;AQID\x1b\\")); err != nil {
		t.Fatal(err)
	}
	frame, err := engine.CaptureFrame()
	if err != nil {
		t.Fatal(err)
	}
	if frame.Graphics.Generation == 0 || len(frame.Graphics.Images) != 1 || len(frame.Graphics.Placements) != 1 {
		t.Fatalf("graphics inventory = %+v", frame.Graphics)
	}
	image := frame.Graphics.Images[0]
	if image.ID != 7 || image.Width != 1 || image.Height != 1 || image.Format != SemanticGraphicRGB || !bytes.Equal(image.Pixels, []byte{1, 2, 3}) {
		t.Fatalf("image = %+v pixels=%v", image, image.Pixels)
	}
	placement := frame.Graphics.Placements[0]
	if placement.ImageID != 7 || !placement.Visible || placement.GridColumns != 1 || placement.GridRows != 1 {
		t.Fatalf("placement = %+v", placement)
	}

	if _, err := engine.ApplyOutput([]byte("\x1b_Ga=d,d=I,i=7,q=2\x1b\\")); err != nil {
		t.Fatal(err)
	}
	afterDelete, err := engine.CaptureFrame()
	if err != nil {
		t.Fatal(err)
	}
	if len(afterDelete.Graphics.Images) != 0 || len(afterDelete.Graphics.Placements) != 0 {
		t.Fatalf("deleted graphics retained: %+v", afterDelete.Graphics)
	}
	if !bytes.Equal(frame.Graphics.Images[0].Pixels, []byte{1, 2, 3}) {
		t.Fatalf("captured pixels alias native memory: %v", frame.Graphics.Images[0].Pixels)
	}
}

func TestRealNativeActorProducesImmutablePresentation(t *testing.T) {
	engine, err := NewNativeSemanticEngine(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	store := NewPresentationStore(4)
	actor, err := NewSessionActor(engine, 20, 4, store)
	if err != nil {
		t.Fatal(err)
	}
	defer actor.Close()
	if _, err := actor.ApplyPTYOutput([]byte("\x1b[?1049h\x1b]8;;https://test\x1b\\界e\u0301\x1b]8;;\x1b\\")); err != nil {
		t.Fatal(err)
	}
	p, ok := store.Latest()
	if !ok || p.Frame.BufferKind != "alternate" || p.Frame.Rows[0].Cells[0].Text != "界" || p.Frame.Rows[0].Cells[0].Hyperlink != "https://test" {
		t.Fatalf("presentation=%+v", p)
	}
	if p.Frame.Rows[0].Cells[0].Width != 2 || p.Frame.Rows[0].Cells[1].Width != 0 {
		t.Fatalf("wide grapheme cells=%+v, want leading width 2 and continuation width 0", p.Frame.Rows[0].Cells[:2])
	}
	if err := actor.Resize(30, 6); err != nil {
		t.Fatal(err)
	}
	if _, err := actor.ApplyPTYOutput([]byte("x")); err != nil {
		t.Fatal(err)
	}
	latest, _ := store.Latest()
	if latest.Geometry.Cols != 30 || latest.Frame.Width != 30 {
		t.Fatalf("geometry=%+v frame=%dx%d", latest.Geometry, latest.Frame.Width, latest.Frame.Height)
	}
}

func TestRealNativePresentationPreservesInverseCellStyle(t *testing.T) {
	engine, err := NewNativeSemanticEngine(4, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if _, err := engine.ApplyOutput([]byte("\x1b[31;44;7mX\x1b[0m")); err != nil {
		t.Fatal(err)
	}
	frame, err := engine.CaptureFrame()
	if err != nil {
		t.Fatal(err)
	}
	cell := frame.Rows[0].Cells[0]
	if cell.Text != "X" || !cell.Style.Inverse || cell.Style.Foreground != "indexed:1" || cell.Style.Background != "indexed:4" {
		t.Fatalf("inverse semantic cell = %+v", cell)
	}
}

func TestNativeCellBackgroundAndIntensity(t *testing.T) {
	engine, err := NewNativeSemanticEngine(12, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	_, err = engine.ApplyOutput([]byte("\x1b[48;2;12;34;56m\x1b[2K\x1b[1m>\x1b[22;2m界\x1b[0m\x1b[2;5H\x1b[44m\x1b[K\x1b[3;1H\x1b[2K\x1b[0m\x1b[2K"))
	if err != nil {
		t.Fatal(err)
	}
	live, err := engine.CaptureFrame()
	if err != nil {
		t.Fatal(err)
	}
	history := engine.(SemanticHistoryEngine)
	anchor, err := history.TrackHistoryCell(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer anchor.Close()
	page, status, err := history.ReadHistory(anchor, 3)
	if err != nil || status != AnchorValid {
		t.Fatal(status, err)
	}
	for _, frame := range []SemanticFrame{live, page} {
		for row, line := range frame.Rows {
			for col, cell := range line.Cells {
				want := "default"
				if row == 0 {
					want = "rgb:0c2238"
				} else if row == 1 && col >= 4 {
					want = "indexed:4"
				}
				if cell.Style.Background != want {
					t.Fatalf("%d,%d: %s want %s", row, col, cell.Style.Background, want)
				}
			}
		}
		if !frame.Rows[0].Cells[0].Style.Bold || !frame.Rows[0].Cells[1].Style.Faint || frame.Rows[0].Cells[1].Width != 2 {
			t.Fatal(frame.Rows[0])
		}
	}
}

func TestProgramReadsNativeThemeReply(t *testing.T) {
	manager := NewManager(ManagerConfig{})
	program := Program{Executable: "/bin/sh", Args: []string{"-c", `stty raw -echo; printf '\033]11;?\033\\'; dd bs=1 count=25 2>/dev/null | od -An -v -tx1 | tr -d ' \n' > reply; printf '\033]2;done\007'; sleep 10`}}
	dir := t.TempDir()
	session, err := manager.CreateProgramSession("colors", dir, program)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.DeleteSession(session.ID) })
	session.SetDefaultColors(0x212223, 0xf9f9f9)
	if err = manager.ActivateSession(session.ID, 80, 24); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond * 10) {
		if _, title := session.ProgramObservation(); title != "done" {
			continue
		}
		data, err := os.ReadFile(dir + "/reply")
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != fmt.Sprintf("%x", []byte("\x1b]11;rgb:f9f9/f9f9/f9f9\x1b\\")) {
			t.Fatalf("reply %s", data)
		}
		return
	}
	t.Fatal("program did not receive its background color reply")
}

func TestThemeQueriesAreControllerOwnedAndNeverReplayed(t *testing.T) {
	manager := NewManager(ManagerConfig{})
	session, err := manager.CreateSession("theme", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.DeleteSession(session.ID)
	for _, id := range []string{"owner", "observer"} {
		if err := session.AttachSemanticView(id, "local", 1); err != nil {
			t.Fatal(err)
		}
	}
	state := session.EnsureSemanticController("owner", "local", 1)
	colors := DefaultColors{Foreground: 0xaabbcc, Background: 0x223344}
	if session.SetControllerDefaultColors("observer", 1, state.Epoch, colors) || session.SetControllerDefaultColors("owner", 1, state.Epoch+1, colors) || !session.SetControllerDefaultColors("owner", 1, state.Epoch, colors) {
		t.Fatal("theme ownership mismatch")
	}
	var replies string
	p, err := session.semanticActor.applyPTYOutput([]byte("\x1b[6n\x1b]11;?\x07"), &replies)
	if err != nil || replies != "\x1b]11;rgb:2222/3333/4444\x07" && replies != "\x1b]11;rgb:2222/3333/4444\x1b\\" {
		t.Fatalf("unexpected replies %q: %v", replies, err)
	}
	latest, _ := session.LatestPresentation()
	if p.State.colorReplies != "" || latest.State.colorReplies != "" {
		t.Fatal("reply leaked into a replayable presentation")
	}
}

func TestRealNativePresentationKeepsRegionalIndicatorGraphemeTogether(t *testing.T) {
	engine, err := NewNativeSemanticEngine(16, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	if _, err := engine.ApplyOutput([]byte("1234567\U0001F1E8\U0001F1F3")); err != nil {
		t.Fatal(err)
	}
	frame, err := engine.CaptureFrame()
	if err != nil {
		t.Fatal(err)
	}
	if got := frame.Rows[0].Cells[7]; got.Text != "\U0001F1E8\U0001F1F3" || got.Width != 2 {
		t.Fatalf("regional indicator cell = %+v, want one width-2 grapheme", got)
	}
	if got := frame.Rows[0].Cells[8]; got.Text != "" || got.Width != 0 {
		t.Fatalf("regional indicator continuation = %+v, want empty width-0 cell", got)
	}
	resetEngine, ok := engine.(SemanticResetEngine)
	if !ok {
		t.Fatal("native semantic engine does not expose reset")
	}
	if err := resetEngine.Reset(); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ApplyOutput([]byte("1234567\U0001F1E8\U0001F1F3")); err != nil {
		t.Fatal(err)
	}
	resetFrame, err := engine.CaptureFrame()
	if err != nil {
		t.Fatal(err)
	}
	if got := resetFrame.Rows[0].Cells[7]; got.Text != "\U0001F1E8\U0001F1F3" || got.Width != 2 {
		t.Fatalf("regional indicator after reset = %+v, want one width-2 grapheme", got)
	}

	// Pi's differential renderer clears and rewrites the same line inside
	// synchronized output. A complete grapheme must not change the row math.
	if _, err := engine.ApplyOutput([]byte("\x1b[?2026h\r\x1b[2K1234567\U0001F1E8\U0001F1F3A\x1b[?2026l")); err != nil {
		t.Fatal(err)
	}
	updated, err := engine.CaptureFrame()
	if err != nil {
		t.Fatal(err)
	}
	if got := updated.Rows[0].Cells[7]; got.Text != "\U0001F1E8\U0001F1F3" || got.Width != 2 {
		t.Fatalf("redrawn regional indicator cell = %+v", got)
	}
	if got := updated.Rows[0].Cells[9]; got.Text != "A" || got.Width != 1 {
		t.Fatalf("redrawn suffix cell = %+v", got)
	}
	for row := 1; row < updated.Height; row++ {
		for column, cell := range updated.Rows[row].Cells {
			if cell.Text != "" {
				t.Fatalf("redraw leaked to row %d column %d: %+v", row, column, cell)
			}
		}
	}
}

func TestRealNativeKeyEncoderUsesCurrentTerminalModes(t *testing.T) {
	for _, test := range []struct {
		name   string
		setup  string
		intent SemanticInput
		want   string
	}{
		{name: "enter", intent: SemanticInput{Kind: "key", Code: "Enter", Action: "press"}, want: "\r"},
		{name: "normal cursor", intent: SemanticInput{Kind: "key", Code: "ArrowUp", Action: "press"}, want: "\x1b[A"},
		{name: "application cursor", setup: "\x1b[?1h", intent: SemanticInput{Kind: "key", Code: "ArrowUp", Action: "press"}, want: "\x1bOA"},
		{name: "control a readline start", intent: SemanticInput{Kind: "key", Code: "KeyA", Text: "a", Action: "press", Modifiers: SemanticModifierControl}, want: "\x01"},
		{name: "control c interrupt", intent: SemanticInput{Kind: "key", Code: "KeyC", Text: "c", Action: "press", Modifiers: SemanticModifierControl}, want: "\x03"},
		{name: "control d eof", intent: SemanticInput{Kind: "key", Code: "KeyD", Text: "d", Action: "press", Modifiers: SemanticModifierControl}, want: "\x04"},
		{name: "control e readline end", intent: SemanticInput{Kind: "key", Code: "KeyE", Text: "e", Action: "press", Modifiers: SemanticModifierControl}, want: "\x05"},
		{name: "control h backspace", intent: SemanticInput{Kind: "key", Code: "KeyH", Text: "h", Action: "press", Modifiers: SemanticModifierControl}, want: "\x08"},
		{name: "control k kill end", intent: SemanticInput{Kind: "key", Code: "KeyK", Text: "k", Action: "press", Modifiers: SemanticModifierControl}, want: "\x0b"},
		{name: "control l clear", intent: SemanticInput{Kind: "key", Code: "KeyL", Text: "l", Action: "press", Modifiers: SemanticModifierControl}, want: "\x0c"},
		{name: "control p previous", intent: SemanticInput{Kind: "key", Code: "KeyP", Text: "p", Action: "press", Modifiers: SemanticModifierControl}, want: "\x10"},
		{name: "control r search", intent: SemanticInput{Kind: "key", Code: "KeyR", Text: "r", Action: "press", Modifiers: SemanticModifierControl}, want: "\x12"},
		{name: "control u kill start", intent: SemanticInput{Kind: "key", Code: "KeyU", Text: "u", Action: "press", Modifiers: SemanticModifierControl}, want: "\x15"},
		{name: "control w delete word", intent: SemanticInput{Kind: "key", Code: "KeyW", Text: "w", Action: "press", Modifiers: SemanticModifierControl}, want: "\x17"},
		{name: "control z suspend", intent: SemanticInput{Kind: "key", Code: "KeyZ", Text: "z", Action: "press", Modifiers: SemanticModifierControl}, want: "\x1a"},
		{name: "alt letter", intent: SemanticInput{Kind: "key", Code: "KeyB", Text: "b", Action: "press", Modifiers: SemanticModifierAlt}, want: "\x1bb"},
		{name: "home", intent: SemanticInput{Kind: "key", Code: "Home", Action: "press"}, want: "\x1b[H"},
		{name: "end", intent: SemanticInput{Kind: "key", Code: "End", Action: "press"}, want: "\x1b[F"},
		{name: "delete", intent: SemanticInput{Kind: "key", Code: "Delete", Action: "press"}, want: "\x1b[3~"},
		{name: "page up", intent: SemanticInput{Kind: "key", Code: "PageUp", Action: "press"}, want: "\x1b[5~"},
		{name: "page down", intent: SemanticInput{Kind: "key", Code: "PageDown", Action: "press"}, want: "\x1b[6~"},
		{name: "shift tab", intent: SemanticInput{Kind: "key", Code: "Tab", Action: "press", Modifiers: SemanticModifierShift}, want: "\x1b[Z"},
		{name: "control left", intent: SemanticInput{Kind: "key", Code: "ArrowLeft", Action: "press", Modifiers: SemanticModifierControl}, want: "\x1b[1;5D"},
		{name: "control right", intent: SemanticInput{Kind: "key", Code: "ArrowRight", Action: "press", Modifiers: SemanticModifierControl}, want: "\x1b[1;5C"},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine, err := NewNativeSemanticEngine(20, 4)
			if err != nil {
				t.Fatal(err)
			}
			defer engine.Close()
			if test.setup != "" {
				if _, err := engine.ApplyOutput([]byte(test.setup)); err != nil {
					t.Fatal(err)
				}
			}
			got, err := engine.EncodeInput(test.intent)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != test.want {
				t.Fatalf("encoded key = %q, want %q", got, test.want)
			}
		})
	}
}

func TestRealNativePasteEncoderUsesCurrentTerminalMode(t *testing.T) {
	for _, test := range []struct {
		name  string
		setup string
		want  string
	}{
		{name: "normal", want: "first\rsecond"},
		{name: "bracketed", setup: "\x1b[?2004h", want: "\x1b[200~first\nsecond\x1b[201~"},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine, err := NewNativeSemanticEngine(20, 4)
			if err != nil {
				t.Fatal(err)
			}
			defer engine.Close()
			if test.setup != "" {
				if _, err := engine.ApplyOutput([]byte(test.setup)); err != nil {
					t.Fatal(err)
				}
			}
			got, err := engine.EncodeInput(SemanticInput{Kind: "paste", Data: []byte("first\nsecond")})
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != test.want {
				t.Fatalf("encoded paste = %q, want %q", got, test.want)
			}
		})
	}
}

func TestRealNativeKeyEncoderCoversEveryControlLetter(t *testing.T) {
	for letter := byte('A'); letter <= 'Z'; letter++ {
		t.Run(string(letter), func(t *testing.T) {
			engine, err := NewNativeSemanticEngine(20, 4)
			if err != nil {
				t.Fatal(err)
			}
			defer engine.Close()
			got, err := engine.EncodeInput(SemanticInput{
				Kind: "key", Code: "Key" + string(letter), Text: string(letter + ('a' - 'A')),
				Action: "press", Modifiers: SemanticModifierControl,
			})
			if err != nil {
				t.Fatal(err)
			}
			want := []byte{letter & 0x1f}
			switch letter {
			case 'I', 'M':
				want = []byte(fmt.Sprintf("\x1b[%d;5u", letter+('a'-'A')))
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("encoded Ctrl+%c = %q, want %q", letter, got, want)
			}
		})
	}
}

func TestRealNativeKeyEncoderCoversTerminalControlPunctuation(t *testing.T) {
	for _, test := range []struct {
		name       string
		code, text string
		modifiers  uint16
		want       []byte
	}{
		{name: "control space", code: "Space", text: " ", modifiers: SemanticModifierControl, want: []byte{0}},
		{name: "control bracket left", code: "BracketLeft", text: "[", modifiers: SemanticModifierControl, want: []byte("\x1b[91;5u")},
		{name: "control backslash", code: "Backslash", text: "\\", modifiers: SemanticModifierControl, want: []byte{0x1c}},
		{name: "control bracket right", code: "BracketRight", text: "]", modifiers: SemanticModifierControl, want: []byte{0x1d}},
		{name: "control caret", code: "Digit6", text: "^", modifiers: SemanticModifierControl | SemanticModifierShift, want: []byte{0x1e}},
		{name: "control underscore", code: "Minus", text: "_", modifiers: SemanticModifierControl | SemanticModifierShift, want: []byte{0x1f}},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine, err := NewNativeSemanticEngine(20, 4)
			if err != nil {
				t.Fatal(err)
			}
			defer engine.Close()
			got, err := engine.EncodeInput(SemanticInput{
				Kind: "key", Code: test.code, Text: test.text, Action: "press", Modifiers: test.modifiers,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, test.want) {
				t.Fatalf("encoded key = %q, want %q", got, test.want)
			}
		})
	}
}

func TestRealNativeKeyReleaseWithoutReportEventsProducesNoPTYBytes(t *testing.T) {
	engine, err := NewNativeSemanticEngine(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	got, err := engine.EncodeInput(SemanticInput{Kind: "key", Code: "Enter", Action: "release"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("default key release encoded unexpected PTY bytes %q", got)
	}
}

func TestRealNativeKeyEncoderReportsKittyKeyboardEvents(t *testing.T) {
	engine, err := NewNativeSemanticEngine(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if _, err := engine.ApplyOutput([]byte("\x1b[>3u")); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name   string
		code   string
		text   string
		action string
		want   string
	}{
		{name: "control a press", code: "KeyA", text: "a", action: "press", want: "\x1b[97;5u"},
		{name: "control a repeat", code: "KeyA", text: "a", action: "repeat", want: "\x1b[97;5:2u"},
		{name: "control a release", code: "KeyA", text: "a", action: "release", want: "\x1b[97;5:3u"},
		{name: "control c", code: "KeyC", text: "c", action: "press", want: "\x1b[99;5u"},
		{name: "control e", code: "KeyE", text: "e", action: "press", want: "\x1b[101;5u"},
		{name: "control k", code: "KeyK", text: "k", action: "press", want: "\x1b[107;5u"},
		{name: "control u", code: "KeyU", text: "u", action: "press", want: "\x1b[117;5u"},
		{name: "control w", code: "KeyW", text: "w", action: "press", want: "\x1b[119;5u"},
		{name: "control z", code: "KeyZ", text: "z", action: "press", want: "\x1b[122;5u"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := engine.EncodeInput(SemanticInput{
				Kind: "key", Code: test.code, Text: test.text, Action: test.action,
				Modifiers: SemanticModifierControl,
			})
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != test.want {
				t.Fatalf("encoded kitty key = %q, want %q", got, test.want)
			}
		})
	}
}

func TestRealNativeActorClearResetsScreenHistoryAndGraphics(t *testing.T) {
	engine, err := NewNativeSemanticEngine(8, 3)
	if err != nil {
		t.Fatal(err)
	}
	store := NewPresentationStore(4)
	actor, err := NewSessionActor(engine, 8, 3, store)
	if err != nil {
		t.Fatal(err)
	}
	defer actor.Close()
	if err := actor.PublishInitialPresentation(); err != nil {
		t.Fatal(err)
	}
	if _, err := actor.ApplyPTYOutput([]byte("one\r\ntwo\r\nthree\r\nfour\x1b_Ga=T,f=24,s=1,v=1,i=7,q=2;AQID\x1b\\")); err != nil {
		t.Fatal(err)
	}
	before, ok := store.Latest()
	if !ok || before.Frame.History.TotalRows <= before.Frame.Height || len(before.Frame.Graphics.Images) != 1 {
		t.Fatalf("pre-clear presentation=%+v", before)
	}

	cleared, err := actor.Clear()
	if err != nil {
		t.Fatal(err)
	}
	if cleared.State.ContentEpoch != 1 || cleared.Sequence != before.Sequence+1 {
		t.Fatalf("clear identity=%+v before=%+v", cleared.State, before.State)
	}
	if cleared.Frame.History.TotalRows != cleared.Frame.Height || cleared.Frame.History.ScreenStartOffset != 0 {
		t.Fatalf("clear history=%+v", cleared.Frame.History)
	}
	if len(cleared.Frame.Graphics.Images) != 0 || len(cleared.Frame.Graphics.Placements) != 0 {
		t.Fatalf("clear graphics=%+v", cleared.Frame.Graphics)
	}
	for _, row := range cleared.Frame.Rows {
		for _, cell := range row.Cells {
			if cell.Text != "" && cell.Text != " " {
				t.Fatalf("clear retained cell text %q", cell.Text)
			}
		}
	}
}

func TestRealNativeHistoryFrontierSupportsDirectSeekWhileLiveOutputAdvances(t *testing.T) {
	engine, err := NewNativeSemanticEngine(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	actor, err := NewSessionActor(engine, 20, 4, NewPresentationStore(4))
	if err != nil {
		t.Fatal(err)
	}
	defer actor.Close()
	var initial strings.Builder
	for index := 0; index < 100; index++ {
		fmt.Fprintf(&initial, "NATIVE_HISTORY_%03d\r\n", index)
	}
	if _, err := actor.ApplyPTYOutput([]byte(initial.String())); err != nil {
		t.Fatal(err)
	}
	first, err := actor.ReadHistory(SemanticHistoryRequest{
		ViewID: "native/viewport", Direction: HistoryEnd, ViewportRows: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := actor.ApplyPTYOutput([]byte("NATIVE_HISTORY_100\r\nNATIVE_HISTORY_101\r\n")); err != nil {
		t.Fatal(err)
	}
	target := max(0, first.Offset-20)
	second, err := actor.ReadHistory(SemanticHistoryRequest{
		ViewID: "native/viewport", Anchor: first.Anchor, SnapshotID: first.SnapshotID,
		Direction: HistoryBackward, Offset: first.Offset, TargetOffset: &target, ViewportRows: 4,
	})
	if err != nil {
		t.Fatalf("native history seek after live output: %v", err)
	}
	if second.Offset != target || second.Revision <= first.Revision || second.Rows != 4 {
		t.Fatalf("native history first=%+v second=%+v", first, second)
	}
}

func TestSemanticCellWidthRejectsUnknownGhosttyWideValue(t *testing.T) {
	for raw, want := range map[int]uint8{0: 1, 1: 2, 2: 0, 3: 0} {
		got, err := semanticCellWidth(raw)
		if err != nil || got != want {
			t.Fatalf("semanticCellWidth(%d)=(%d, %v), want (%d, nil)", raw, got, err, want)
		}
	}
	if _, err := semanticCellWidth(4); err == nil {
		t.Fatal("unknown Ghostty wide value was accepted")
	}
}

func TestRealNativeActorPreservesIndexedAndRGBColors(t *testing.T) {
	engine, err := NewNativeSemanticEngine(4, 2)
	if err != nil {
		t.Fatal(err)
	}
	store := NewPresentationStore(2)
	actor, err := NewSessionActor(engine, 4, 2, store)
	if err != nil {
		t.Fatal(err)
	}
	defer actor.Close()
	if _, err := actor.ApplyPTYOutput([]byte("\x1b[38;2;1;2;3;41mX\x1b[0m")); err != nil {
		t.Fatal(err)
	}
	presentation, ok := store.Latest()
	if !ok {
		t.Fatal("presentation unavailable")
	}
	style := presentation.Frame.Rows[0].Cells[0].Style
	if style.Foreground != "rgb:010203" || style.Background != "indexed:1" {
		t.Fatalf("style = %+v", style)
	}
}

func TestSessionPTYOutputPublishesNativePresentationAsTheDisplayAuthority(t *testing.T) {
	engine, err := NewNativeSemanticEngine(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	store := NewPresentationStore(4)
	actor, _ := NewSessionActor(engine, 20, 4, store)
	session := &Session{config: newSessionConfig(ManagerConfig{Logger: NopLogger{}}), semanticActor: actor, presentationStore: store, lastAppliedCols: 20, lastAppliedRows: 4, geometryGeneration: 1}
	session.processRawPTYData([]byte("session界"))
	p, ok := session.LatestPresentation()
	if !ok || p.Frame.Rows[0].Cells[7].Text != "界" {
		t.Fatalf("presentation=%+v ok=%v", p, ok)
	}
	session.cleanup()
}

func TestSessionResizeAndInputUseSameNativeActor(t *testing.T) {
	engine, err := NewNativeSemanticEngine(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	store := NewPresentationStore(8)
	actor, _ := NewSessionActor(engine, 20, 4, store)
	var writes [][]byte
	session := &Session{config: newSessionConfig(ManagerConfig{Logger: NopLogger{}}), PTY: &os.File{}, semanticActor: actor, presentationStore: store, lastAppliedCols: 20, lastAppliedRows: 4, geometryGeneration: 1, setPTYSize: func(*os.File, *pty.Winsize) error { return nil }, writePTY: func(data []byte) (int, error) {
		writes = append(writes, append([]byte(nil), data...))
		return len(data), nil
	}}
	if err := session.AttachSemanticView("view", "p", 1); err != nil {
		t.Fatal(err)
	}
	if err := session.ResizePTY(30, 6); err != nil {
		t.Fatal(err)
	}
	if err := session.Interact("view", "p", 1, 0, []byte("echo ok\n")); err != nil {
		t.Fatal(err)
	}
	if len(writes) != 1 || string(writes[0]) != "echo ok\n" {
		t.Fatalf("writes=%q", writes)
	}
	if _, err := actor.ApplyPTYOutput([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	p, _ := store.Latest()
	if p.Geometry.Cols != 30 || p.Frame.Width != 30 {
		t.Fatalf("presentation=%+v", p)
	}
	session.cleanup()
}

func TestSessionResizePublishesPresentationWithCanonicalGeometry(t *testing.T) {
	engine, err := NewNativeSemanticEngine(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	store := NewPresentationStore(8)
	actor, err := NewSessionActor(engine, 20, 4, store)
	if err != nil {
		t.Fatal(err)
	}
	session := &Session{
		config: newSessionConfig(ManagerConfig{Logger: NopLogger{}}),
		PTY:    &os.File{}, isActive: true, semanticActor: actor, presentationStore: store,
		connections:     map[string]*ConnectionInfo{"view": {ConnID: "view", Cols: 20, Rows: 4}},
		lastAppliedCols: 20, lastAppliedRows: 4, geometryGeneration: 1,
		setPTYSize: func(*os.File, *pty.Winsize) error { return nil },
	}
	defer session.cleanup()
	if err := actor.PublishInitialPresentation(); err != nil {
		t.Fatal(err)
	}
	var presentations []SemanticPresentation
	session.liveAttachments = map[string]liveAttachment{"view": {generation: 1, subscriber: LiveSubscriber{
		OnPresentation: func(p SemanticPresentation) bool {
			presentations = append(presentations, p)
			return true
		},
	}}}
	if _, err := session.ApplyConnectionSize("view", 40, 8); err != nil {
		t.Fatal(err)
	}
	if len(presentations) != 1 {
		t.Fatalf("resize presentation notifications=%d, want 1", len(presentations))
	}
	got := presentations[0]
	canonical := session.CanonicalGeometry()
	if got.Geometry != canonical || got.Frame.Width != 40 || got.Frame.Height != 8 {
		t.Fatalf("resize presentation=%+v frame=%dx%d", got.Geometry, got.Frame.Width, got.Frame.Height)
	}
}

func TestSameSizeReconnectRefreshKeepsOneCanonicalGeometryGeneration(t *testing.T) {
	engine, err := NewNativeSemanticEngine(20, 5)
	if err != nil {
		t.Fatal(err)
	}
	store := NewPresentationStore(8)
	actor, err := NewSessionActor(engine, 20, 5, store)
	if err != nil {
		t.Fatal(err)
	}
	session := &Session{
		config: newSessionConfig(ManagerConfig{Logger: NopLogger{}}),
		PTY:    &os.File{}, isActive: true, semanticActor: actor, presentationStore: store,
		connections:     map[string]*ConnectionInfo{"view": {ConnID: "view", Cols: 20, Rows: 5}},
		lastAppliedCols: 20, lastAppliedRows: 5, geometryGeneration: 1,
		setPTYSize:       func(*os.File, *pty.Winsize) error { return nil },
		requestPTYRedraw: func(*os.File) error { return nil },
	}
	defer session.cleanup()
	if err := actor.PublishInitialPresentation(); err != nil {
		t.Fatal(err)
	}

	geometry, err := session.ApplyConnectionSizeForAttach("view", 20, 5)
	if err != nil {
		t.Fatal(err)
	}
	presentation, ok := store.Latest()
	if !ok {
		t.Fatal("same-size reconnect did not publish a fresh presentation")
	}
	if presentation.Geometry != geometry {
		t.Fatalf("presentation geometry=%+v, canonical=%+v", presentation.Geometry, geometry)
	}
}

func TestDetachedNativeOutputKeepsLatestPresentationWithoutBackpressure(t *testing.T) {
	engine, err := NewNativeSemanticEngine(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	store := NewPresentationStore(2)
	actor, err := NewSessionActor(engine, 20, 4, store)
	if err != nil {
		t.Fatal(err)
	}
	session := &Session{
		config:        newSessionConfig(ManagerConfig{Logger: NopLogger{}}),
		semanticActor: actor, presentationStore: store,
		lastAppliedCols: 20, lastAppliedRows: 4, geometryGeneration: 1,
	}
	defer session.cleanup()
	for index := 0; index < 20; index++ {
		session.processRawPTYData([]byte("x"))
	}
	latest, ok := session.LatestPresentation()
	if !ok || latest.Sequence != 20 {
		t.Fatalf("detached latest presentation=%+v ok=%v", latest, ok)
	}
}

func TestReservedInputDetachedNativePTY(t *testing.T) {
	manager := NewManager(ManagerConfig{Logger: NopLogger{}})
	s, err := manager.CreateProgramSession("detached", t.TempDir(), Program{Executable: "/bin/sh", Args: []string{"-c", "echo READY; read -r line; i=0; while [ $i -lt 30 ]; do echo $i; i=$((i+1)); done; echo RESULT-$line; read -r finish"}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Cleanup()
	g := s.CanonicalGeometry()
	if err := manager.ActivateSession(s.ID, g.Cols, g.Rows); err != nil {
		t.Fatal(err)
	}
	owner, err := s.ReserveInput()
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Release()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	wait := func(text string) SemanticPresentation {
		var seq uint64
		for {
			p, err := s.WaitPresentation(ctx, seq)
			if err != nil {
				t.Fatal(err)
			}
			seq = p.Sequence
			var b strings.Builder
			for _, row := range p.Frame.Rows {
				for _, c := range row.Cells {
					b.WriteString(c.Text)
				}
			}
			if strings.Contains(b.String(), text) {
				return p
			}
		}
	}
	initial := wait("READY")
	if err := owner.Send(ctx, initial.Sequence, SemanticInput{Kind: "text", Text: "abc"}, true); err != nil {
		t.Fatal(err)
	}
	result := wait("RESULT-abc")
	if result.Geometry.Cols != 80 || result.Geometry.Rows != 24 || result.Frame.History.ScreenStartOffset < 1 {
		t.Fatal(result.Geometry, result.Frame.History)
	}
	history, err := s.HistoryRows(result.Sequence, 0, 1)
	if err != nil || len(history.Rows) != 1 {
		t.Fatal(err)
	}
	owner.Release()
	if err := s.WriteData("finish\n"); err != nil {
		t.Fatal(err)
	}
}

// A real PTY with echo disabled exercises input that does not advance the frame.
func TestCooperativeInputNativePTY(t *testing.T) {
	m := NewManager(ManagerConfig{Logger: NopLogger{}})
	defer m.Cleanup()
	s, err := m.CreateProgramSession("cooperative", t.TempDir(), Program{Executable: "/bin/sh", Args: []string{"-c", "stty -echo; echo READY; read -r a; echo FIRST-$a; read -r b; echo SECOND-$b; read -r end"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = m.ActivateSession(s.ID, 80, 24); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	wait := func(want string) uint64 {
		var seq uint64
		for {
			p, e := s.WaitPresentation(ctx, seq)
			if e != nil {
				t.Fatal(e)
			}
			seq = p.Sequence
			var b strings.Builder
			for _, row := range p.Frame.Rows {
				for _, c := range row.Cells {
					b.WriteString(c.Text)
				}
			}
			if strings.Contains(b.String(), want) {
				return seq
			}
		}
	}
	seq := wait("READY")
	r, err := s.ReserveCooperativeInput(s.ToSessionInfo().ExecutionContext.Application, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	before, err := r.State()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AttachSemanticView("a", "local", 1); err != nil {
		t.Fatal(err)
	}
	if err = s.Interact("a", "local", 1, 0, []byte("human")); err != nil {
		t.Fatalf("human typing while sharing: %v", err)
	}
	intent := SemanticInput{Kind: "text", Text: "agent"}
	if err = r.Send(ctx, seq, before.Revision, intent, true); err != ErrUserInputActive {
		t.Fatal(err)
	}
	if err = s.Interact("a", "local", 1, s.Controller().Epoch, []byte{13}); err != nil {
		t.Fatal(err)
	}
	seq = wait("FIRST-human")
	blocked, _ := r.State()
	if !blocked.Protected {
		t.Fatal("unverified prompt released the keyboard")
	}
	if err = r.Continue(blocked.Revision, s.Controller()); err != nil {
		t.Fatal(err)
	}
	if err = r.Send(ctx, seq, before.Revision, intent, true); err != ErrPresentationChanged {
		t.Fatal(err)
	}
	next, _ := r.State()
	if err = r.Send(ctx, seq, next.Revision, intent, true); err != nil {
		t.Fatal(err)
	}
	wait("SECOND-agent")
}
