package textview

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fogleman/gg"
	"github.com/muesli/reflow/wordwrap"
	"github.com/rubiojr/go-pirateaudio/display"
)

type TextView struct {
	FontSize         int // font size
	LineSep          int // distance between lines in pixels
	vpos             int
	hpos             int
	dc               *gg.Context
	width            int
	margin           int
	dsp              *display.Display
	ownsDisplay      bool
	fgColor, bgColor Color
}

type Options struct {
	FontSize int
	FontPath string
	BGColor  Color
	FGColor  Color
}

var DefaultOpts = Options{
	FontSize: 16,
	BGColor:  Color{0, 0, 0},
	FGColor:  Color{255, 255, 255},
}

type Color [3]int

var YELLOW = Color{255, 255, 0}
var GREEN = Color{0, 255, 0}

func New() *TextView {
	tv, err := Open()
	if err != nil {
		panic(err)
	}
	return tv
}

func NewWithOptions(opts Options) *TextView {
	tv, err := OpenWithOptions(opts)
	if err != nil {
		panic(err)
	}
	return tv
}

// Open creates a text view and returns initialization errors to the caller.
func Open() (*TextView, error) {
	return OpenWithOptions(DefaultOpts)
}

// OpenWithOptions creates a configured text view.
func OpenWithOptions(opts Options) (*TextView, error) {
	tv, err := build(opts)
	if err != nil {
		return nil, err
	}
	tv.dsp, err = display.Init()
	if err != nil {
		return nil, err
	}
	tv.ownsDisplay = true
	return tv, nil
}

// OpenWithDisplay creates a text view using an existing display.
// Closing the text view does not close the supplied display.
func OpenWithDisplay(dsp *display.Display, opts Options) (*TextView, error) {
	if dsp == nil {
		return nil, errors.New("textview: display is nil")
	}
	tv, err := build(opts)
	if err != nil {
		return nil, err
	}
	tv.dsp = dsp
	return tv, nil
}

func build(opts Options) (*TextView, error) {
	if opts.FontSize <= 0 {
		return nil, errors.New("textview: font size must be positive")
	}
	tv := &TextView{FontSize: opts.FontSize}
	tv.LineSep = 2
	tv.vpos = tv.FontSize
	tv.margin = 2
	tv.hpos = tv.margin
	tv.width = 240
	tv.dc = gg.NewContext(tv.width, tv.width)
	tv.bgColor = opts.BGColor
	tv.fgColor = opts.FGColor
	if err := tv.loadFont(opts.FontPath); err != nil {
		return nil, err
	}
	tv.clearContext()

	return tv, nil
}

func (t *TextView) loadFont(path string) error {
	fonts := []string{
		path,
		"/usr/share/fonts/truetype/roboto/unhinted/RobotoTTF/Roboto-Medium.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
	}

	var loadErr error
	for _, f := range fonts {
		if f == "" {
			continue
		}
		if _, err := os.Stat(f); err == nil {
			if err := t.dc.LoadFontFace(f, float64(t.FontSize)); err != nil {
				loadErr = errors.Join(loadErr, fmt.Errorf("load %s: %w", f, err))
				continue
			}
			return nil
		}
	}
	if loadErr != nil {
		return fmt.Errorf("textview: could not load a TTF font: %w", loadErr)
	}
	return errors.New("textview: could not find a TTF font")
}

func (t *TextView) drawText(text string) {
	text = wordwrap.String(text, t.width*2/t.FontSize)
	if strings.Contains(text, "\n") {
		s := strings.Split(text, "\n")
		for _, i := range s {
			t.drawText(i)
		}
	}

	if !strings.Contains(text, "\n") {
		if t.vpos >= t.width {
			t.clearContext()
			t.vpos = t.FontSize
		}
		t.dc.DrawString(text, float64(t.margin), float64(t.vpos))
		t.vpos += t.FontSize + t.LineSep
	}
}

func (t *TextView) DrawChars(text string) error {
	var drawn strings.Builder
	for _, s := range text {
		drawn.WriteString(string(s))
		if err := t.Draw(drawn.String()); err != nil {
			return err
		}
		t.clearContext()
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

func (t *TextView) clearContext() {
	t.dc.SetRGB255(t.bgColor[0], t.bgColor[1], t.bgColor[2])
	//t.dc.SetRGB(0, 0, 0)
	t.dc.Clear()
	t.dc.SetRGB255(t.fgColor[0], t.fgColor[1], t.fgColor[2])
}

func (t *TextView) Draw(text string) error {
	t.drawText(text)
	err := t.drawToDisplay()
	t.resetPos()
	return err
}

func (t *TextView) resetPos() {
	t.vpos = t.FontSize
	t.hpos = t.margin
}

func (t *TextView) drawToDisplay() error {
	return t.dsp.DrawRAW(t.dc.Image())
}

func (t *TextView) DrawFrames(textFrames []string) error {
	for _, f := range textFrames {
		if err := t.Draw(f); err != nil {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

// Close powers down and releases the display.
func (t *TextView) Close() error {
	if t == nil || t.dsp == nil || !t.ownsDisplay {
		return nil
	}
	return t.dsp.Close()
}
