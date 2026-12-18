package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sync"
)

func EncodeSemanticPresentation(p SemanticPresentation) ([]byte, error) {
	if err := validateSemanticPresentationCursor(p); err != nil {
		return nil, err
	}
	wire := map[string]any{
		"v": 1, "sequence": p.Sequence, "geometry": p.Geometry, "state": p.State,
		"frame": semanticFrameWire(p.Frame),
	}
	data, err := json.Marshal(wire)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > 256*1024 {
		return nil, ErrPresentationBackpressure
	}
	return data, nil
}

type semanticWireCell [4]any
type semanticWireStyle [5]any

func semanticFrameWire(frame SemanticFrame) map[string]any {
	styles := make([]semanticWireStyle, 0, 16)
	styleInverses := make([]bool, 0, 16)
	var faintStyles []int
	styleIndex := make(map[SemanticStyle]int)
	rows := make([][]semanticWireCell, len(frame.Rows))
	for y, row := range frame.Rows {
		rows[y] = make([]semanticWireCell, len(row.Cells))
		for x, cell := range row.Cells {
			index, ok := styleIndex[cell.Style]
			if !ok {
				index = len(styles)
				styleIndex[cell.Style] = index
				styles = append(styles, semanticWireStyle{cell.Style.Foreground, cell.Style.Background, cell.Style.Bold, cell.Style.Italic, cell.Style.Underline})
				styleInverses = append(styleInverses, cell.Style.Inverse)
				if cell.Style.Faint {
					faintStyles = append(faintStyles, index)
				}
			}
			rows[y][x] = semanticWireCell{cell.Text, cell.Width, index, cell.Hyperlink}
		}
	}
	graphics := frame.Graphics
	if graphics.Images == nil {
		graphics.Images = []SemanticGraphicImage{}
	}
	if graphics.Placements == nil {
		graphics.Placements = []SemanticGraphicPlacement{}
	}
	wire := map[string]any{
		"width": frame.Width, "height": frame.Height, "bufferKind": frame.BufferKind,
		"cursor": frame.Cursor, "history": frame.History, "graphics": graphics,
		"styles": styles, "styleInverses": styleInverses, "rows": rows,
	}
	if frame.WheelGeneration != 0 {
		wire["wheelGeneration"] = frame.WheelGeneration
		if frame.PointerReporting {
			wire["pointerReporting"] = true
		}
	}
	if len(faintStyles) != 0 {
		wire["faintStyles"] = faintStyles
	}
	return wire
}

var semanticRGBPattern = regexp.MustCompile(`^rgb:[0-9a-fA-F]{6}$`)

func validateSemanticPresentationCursor(p SemanticPresentation) error {
	cursor := p.Frame.Cursor
	if p.Frame.Width <= 0 || p.Frame.Height <= 0 || cursor.X < 0 || cursor.X >= p.Frame.Width || cursor.Y < 0 || cursor.Y >= p.Frame.Height {
		return errors.New("semantic cursor is outside the frame")
	}
	switch cursor.Shape {
	case "bar", "block", "underline", "hollow":
	default:
		return fmt.Errorf("invalid semantic cursor shape %q", cursor.Shape)
	}
	if cursor.Color != "" && !semanticRGBPattern.MatchString(cursor.Color) {
		return errors.New("invalid semantic cursor color")
	}
	return nil
}

var ErrPresentationBackpressure = errors.New("presentation reliable FIFO is full")

// SemanticPresentation is the only replaceable display unit for a v4 session.
// State and frame are published atomically and are always captured from one actor cut.
type SemanticPresentation struct {
	Sequence uint64           `json:"sequence"`
	Geometry TerminalGeometry `json:"geometry"`
	State    TerminalState    `json:"state"`
	Frame    SemanticFrame    `json:"frame"`
}

type TerminalState struct {
	colorReplies string
	Sequence     uint64 `json:"sequence"`
	ContentEpoch uint64 `json:"contentEpoch"`
	Title        string `json:"title,omitempty"`
	Bell         uint64 `json:"bell,omitempty"`
}

type SemanticFrame struct {
	PointerReporting bool                   `json:"pointerReporting,omitempty"`
	WheelGeneration  uint64                 `json:"wheelGeneration,omitempty"`
	Width            int                    `json:"width"`
	Height           int                    `json:"height"`
	Rows             []SemanticRow          `json:"rows"`
	Cursor           SemanticCursor         `json:"cursor"`
	BufferKind       string                 `json:"bufferKind"`
	History          SemanticHistorySummary `json:"history"`
	Graphics         SemanticGraphics       `json:"graphics"`
}

// SemanticHistorySummary is captured from the same engine ownership window as
// the frame. It gives views bounded rail geometry without exposing row IDs or
// native anchors; page content still requires an attachment-bound opaque token.
type SemanticHistorySummary struct {
	Revision              uint64 `json:"revision"`
	TotalRows             int    `json:"totalRows"`
	ScreenStartOffset     int    `json:"screenStartOffset"`
	HistoryEpoch          uint64 `json:"historyEpoch"`
	FirstRowOrdinal       uint64 `json:"firstRowOrdinal"`
	ScreenStartRowOrdinal uint64 `json:"screenStartRowOrdinal"`
}

type SemanticRow struct {
	Cells []SemanticCell `json:"cells"`
}
type SemanticCell struct {
	Text      string        `json:"text"`
	Hyperlink string        `json:"hyperlink,omitempty"`
	Width     uint8         `json:"width"`
	Style     SemanticStyle `json:"style"`
}
type SemanticStyle struct {
	Foreground string `json:"foreground"`
	Background string `json:"background"`
	Bold       bool   `json:"bold,omitempty"`
	Faint      bool   `json:"faint,omitempty"`
	Italic     bool   `json:"italic,omitempty"`
	Underline  bool   `json:"underline,omitempty"`
	Inverse    bool   `json:"inverse,omitempty"`
}
type SemanticCursor struct {
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Visible  bool   `json:"visible"`
	Shape    string `json:"shape"`
	Blinking bool   `json:"blinking"`
	WideTail bool   `json:"wideTail,omitempty"`
	Color    string `json:"color,omitempty"`
}
type SemanticGraphicFormat uint8

const (
	SemanticGraphicRGB SemanticGraphicFormat = iota
	SemanticGraphicRGBA
	semanticGraphicPNG
	SemanticGraphicGrayAlpha
	SemanticGraphicGray
)

type SemanticGraphicImage struct {
	ID         uint32                `json:"id"`
	Width      uint32                `json:"width"`
	Height     uint32                `json:"height"`
	Format     SemanticGraphicFormat `json:"format"`
	Generation uint64                `json:"generation"`
	Pixels     []byte                `json:"pixels"`
}

type SemanticGraphicPlacement struct {
	ImageID        uint32 `json:"imageId"`
	PlacementID    uint32 `json:"placementId"`
	Z              int32  `json:"z"`
	ViewportColumn int32  `json:"viewportColumn"`
	ViewportRow    int32  `json:"viewportRow"`
	GridColumns    uint32 `json:"gridColumns"`
	GridRows       uint32 `json:"gridRows"`
	Visible        bool   `json:"visible"`
	Virtual        bool   `json:"virtual"`
}

type SemanticGraphics struct {
	Generation uint64                     `json:"generation"`
	Images     []SemanticGraphicImage     `json:"images"`
	Placements []SemanticGraphicPlacement `json:"placements"`
}

func clonePresentation(in SemanticPresentation) SemanticPresentation {
	out := in
	out.Frame.Rows = append([]SemanticRow(nil), in.Frame.Rows...)
	for i := range out.Frame.Rows {
		out.Frame.Rows[i].Cells = append([]SemanticCell(nil), in.Frame.Rows[i].Cells...)
	}
	out.Frame.Graphics.Images = append([]SemanticGraphicImage(nil), in.Frame.Graphics.Images...)
	for i := range out.Frame.Graphics.Images {
		out.Frame.Graphics.Images[i].Pixels = append([]byte(nil), in.Frame.Graphics.Images[i].Pixels...)
	}
	out.Frame.Graphics.Placements = append([]SemanticGraphicPlacement(nil), in.Frame.Graphics.Placements...)
	return out
}

// PresentationStore owns the latest immutable Presentation for bootstrap and
// diagnostics. Live delivery receives the exact value returned by the actor.
type PresentationStore struct {
	mu                  sync.Mutex
	changed             chan struct{}
	latest              SemanticPresentation
	encodedSequence     uint64
	encodedPresentation []byte
	closed              bool
}

func NewPresentationStore(_ int) *PresentationStore {
	return &PresentationStore{}
}

func (s *PresentationStore) Publish(p SemanticPresentation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errSessionClosed
	}
	s.latest = clonePresentation(p)
	s.signalLocked()
	if s.encodedSequence != p.Sequence {
		s.encodedSequence = 0
		s.encodedPresentation = nil
	}
	return nil
}

func (s *PresentationStore) Latest() (SemanticPresentation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latest.Sequence == 0 {
		return SemanticPresentation{}, false
	}
	return clonePresentation(s.latest), true
}

func (s *PresentationStore) Close() { s.mu.Lock(); s.closed = true; s.signalLocked(); s.mu.Unlock() }
func (s *PresentationStore) signalLocked() {
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
}

// WaitPresentation returns the latest snapshot newer than after. Detached
// readers do not retain queued frames or participate in geometry arbitration.
func (s *Session) WaitPresentation(ctx context.Context, after uint64) (SemanticPresentation, error) {
	s.mu.RLock()
	store := s.presentationStore
	s.mu.RUnlock()
	if store == nil {
		return SemanticPresentation{}, errSessionClosed
	}
	for {
		if err := ctx.Err(); err != nil {
			return SemanticPresentation{}, err
		}
		store.mu.Lock()
		if store.closed {
			store.mu.Unlock()
			return SemanticPresentation{}, errSessionClosed
		}
		if store.latest.Sequence > after {
			p := clonePresentation(store.latest)
			store.mu.Unlock()
			return p, nil
		}
		if store.changed == nil {
			store.changed = make(chan struct{})
		}
		ch := store.changed
		store.mu.Unlock()
		select {
		case <-ctx.Done():
			return SemanticPresentation{}, ctx.Err()
		case <-ch:
		}
	}
}

// Encode returns the immutable wire representation for a published
// Presentation. Multiple live attachments share one encoding operation while
// each caller receives owned bytes that it may queue independently.
func (s *PresentationStore) Encode(p SemanticPresentation) ([]byte, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errSessionClosed
	}
	if s.latest.Sequence == p.Sequence && s.encodedSequence == p.Sequence && len(s.encodedPresentation) > 0 {
		data := append([]byte(nil), s.encodedPresentation...)
		s.mu.Unlock()
		return data, nil
	}
	s.mu.Unlock()

	data, err := EncodeSemanticPresentation(p)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if !s.closed && s.latest.Sequence == p.Sequence {
		s.encodedSequence = p.Sequence
		s.encodedPresentation = append(s.encodedPresentation[:0], data...)
	}
	s.mu.Unlock()
	return data, nil
}

func (s *Session) LatestPresentation() (SemanticPresentation, bool) {
	if s == nil {
		return SemanticPresentation{}, false
	}
	s.mu.RLock()
	store := s.presentationStore
	s.mu.RUnlock()
	if store == nil {
		return SemanticPresentation{}, false
	}
	return store.Latest()
}

func (s *Session) EncodeSemanticPresentation(p SemanticPresentation) ([]byte, error) {
	if s == nil {
		return nil, errSessionClosed
	}
	s.mu.RLock()
	store := s.presentationStore
	s.mu.RUnlock()
	if store == nil {
		return nil, errors.New("semantic presentation store is unavailable")
	}
	return store.Encode(p)
}
