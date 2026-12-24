//go:build floeterm_native

package terminal

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestZshPromptReflow(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh unavailable")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", "")
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte("PROMPT='P> '\nRPROMPT=''\n"), 0600); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	manager := NewManager(ManagerConfig{
		ShellArgsProvider: DefaultShellArgsProvider{ShellInitBaseDir: base, EnableCommandLifecycle: true},
		ShellInitWriter:   DefaultShellInitWriter{BaseDir: base, EnableCommandLifecycle: true},
	})
	s, err := manager.CreateShellSession("reflow", home, zsh, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.DeleteSession(s.ID) })
	if err := manager.ActivateSession(s.ID, 80, 24); err != nil {
		t.Fatal(err)
	}
	// Read actual cells, including gaps and empty lines. Only wide tails occupy
	// a column without contributing another character.
	lines := func(f SemanticFrame) []string {
		out := make([]string, len(f.Rows))
		for i, row := range f.Rows {
			var b strings.Builder
			for _, c := range row.Cells {
				if c.Width == 0 {
					continue
				}
				if c.Text == "" {
					b.WriteByte(' ')
				} else {
					b.WriteString(c.Text)
				}
			}
			out[i] = strings.TrimRight(b.String(), " ")
		}
		return out
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var p SemanticPresentation
	nextRow := 0
	wait := func(last string) {
		t.Helper()
		for {
			next, err := s.WaitPresentation(ctx, p.Sequence)
			if err != nil {
				t.Fatalf("waiting for %q: %v, rows=%q", last, err, lines(p.Frame))
			}
			p = next
			if i := slices.Index(lines(p.Frame)[nextRow:], last); i >= 0 {
				nextRow += i + 1
				return
			}
		}
	}
	write := func(input string) {
		t.Helper()
		if err := s.WriteData(input); err != nil {
			t.Fatal(err)
		}
	}
	wait("P>")
	// A foreground program handles SIGINT and exits without printing a newline.
	const first = "sh -c 'trap \"exit 0\" INT; echo READY; read x'"
	write(first + "\r")
	wait("READY")
	write("\x03")
	wait("P>")
	want := []string{"P> " + first, "READY", "^C"}
	for _, item := range []struct{ command, output string }{
		{"printf 'ok\\n'", "ok"},
		{"printf 'partial'", "partial"},
		{"printf '中文🙂'", "中文🙂"},
	} {
		write(item.command + "\r")
		wait("P>")
		want = append(want, "P> "+item.command, item.output)
	}
	for _, n := range []int{79, 80, 81, 190} {
		command := fmt.Sprintf("printf '%%0%dd' 0", n)
		write(command + "\r")
		wait("P>")
		want = append(want, "P> "+command, strings.Repeat("0", n))
	}
	// Keep the foreground process still so ZLE cannot redraw over a bad resize.
	last := "echo ACTIVE; read x; : " + strings.Repeat("x", 90)
	write(last + "\r")
	wait("ACTIVE")
	want = append(want, "P> "+last, "ACTIVE")
	if err := s.AttachSemanticView("view", "local", 1); err != nil {
		t.Fatal(err)
	}
	s.EnsureSemanticController("view", "local", 1)
	attachment, err := s.AttachSemanticLiveConnection("view", 1, 174, 50, LiveSubscriber{})
	if err != nil {
		t.Fatal(err)
	}
	defer attachment.Detach()
	for _, width := range []int{174, 64, 174} {
		if _, err := s.ApplySemanticControllerSize("view", width, 50, false); err != nil {
			t.Fatal(err)
		}
		resized, ok := s.LatestPresentation()
		f := resized.Frame
		if !ok || f.Width != width || f.Height != 50 {
			t.Fatalf("unexpected frame %dx%d", f.Width, f.Height)
		}
		var expected []string
		for _, line := range want {
			// Only the long ASCII rows cross a cell boundary in this fixture.
			for len(line) > width {
				expected = append(expected, line[:width])
				line = line[width:]
			}
			expected = append(expected, line)
		}
		observed := lines(f)
		if f.Cursor.X != 0 || f.Cursor.Y != len(expected) || !slices.Equal(observed[:len(expected)], expected) {
			t.Fatalf("width %d: cursor=(%d,%d) rows=%q, want %q", width, f.Cursor.X, f.Cursor.Y, observed[:f.Cursor.Y+1], expected)
		}
	}
}
