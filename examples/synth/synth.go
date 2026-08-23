package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"log"
	"math"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/fogleman/gg"
	"github.com/gopxl/beep/v2/effects"
	"github.com/rubiojr/go-pirateaudio/audio"
	"github.com/rubiojr/go-pirateaudio/buttons"
	"github.com/rubiojr/go-pirateaudio/display"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

const (
	displaySize       = 240
	noteCount         = 4
	animationDuration = 420 * time.Millisecond
	frameInterval     = 100 * time.Millisecond
)

type buttonRegistration func(func(), ...buttons.Option) (*buttons.Button, error)

type synthNote struct {
	button    string
	name      string
	frequency float64
	color     color.RGBA
	register  buttonRegistration
}

type noteEvent struct {
	index   int
	pressed time.Time
}

type visualState struct {
	pressed    [noteCount]time.Time
	latest     int
	sampleRate int
}

// synthRenderer owns one mutable frame and is used by a single render loop.
type synthRenderer struct {
	background *image.RGBA
	frame      *image.RGBA
	context    *gg.Context
}

var (
	accentColor = color.RGBA{R: 61, G: 220, B: 188, A: 255}
	synthNotes  = [noteCount]synthNote{
		{button: "A", name: "C4", frequency: 261.63, color: color.RGBA{R: 255, G: 92, B: 115, A: 255}, register: buttons.OnButtonAPressed},
		{button: "B", name: "E4", frequency: 329.63, color: color.RGBA{R: 255, G: 194, B: 71, A: 255}, register: buttons.OnButtonBPressed},
		{button: "X", name: "G4", frequency: 392.00, color: accentColor, register: buttons.OnButtonXPressed},
		{button: "Y", name: "C5", frequency: 523.25, color: color.RGBA{R: 161, G: 113, B: 255, A: 255}, register: buttons.OnButtonYPressed},
	}
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (err error) {
	engine, err := audio.New()
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, engine.Close())
	}()

	dsp, err := display.Init()
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, dsp.Close())
	}()
	if err := dsp.Rotate(display.ROTATION_270); err != nil {
		return fmt.Errorf("rotate display: %w", err)
	}

	envelope := audio.ADSR{
		Attack:  5 * time.Millisecond,
		Decay:   60 * time.Millisecond,
		Sustain: 0.55,
		Release: 180 * time.Millisecond,
	}
	// Keep GPIO callbacks non-blocking while absorbing normal bursts of presses.
	noteEvents := make(chan noteEvent, 16)
	registered := make([]*buttons.Button, 0, noteCount)
	defer func() {
		for _, button := range registered {
			if closeErr := button.Close(); closeErr != nil {
				err = errors.Join(err, fmt.Errorf("close button: %w", closeErr))
			}
		}
	}()

	for noteIndex, note := range synthNotes {
		noteIndex := noteIndex
		button, registerErr := note.register(func() {
			select {
			case noteEvents <- noteEvent{index: noteIndex, pressed: time.Now()}:
			default:
			}
		})
		if registerErr != nil {
			return fmt.Errorf("register %s button: %w", note.name, registerErr)
		}
		registered = append(registered, button)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	visualEvents := make(chan noteEvent, 8)
	renderDone := make(chan error, 1)
	go func() {
		renderDone <- renderDisplay(ctx, dsp, visualEvents, int(engine.SampleRate()))
	}()

	log.Print("synth ready: A=C4 B=E4 X=G4 Y=C5")
	return serveSynth(ctx, engine, envelope, noteEvents, visualEvents, renderDone)
}

func serveSynth(ctx context.Context, engine *audio.Engine, envelope audio.ADSR, noteEvents <-chan noteEvent, visualEvents chan<- noteEvent, renderDone <-chan error) error {
	for {
		select {
		case <-ctx.Done():
			if renderErr := <-renderDone; renderErr != nil {
				return fmt.Errorf("render display: %w", renderErr)
			}
			return nil
		case renderErr := <-renderDone:
			if renderErr != nil {
				return fmt.Errorf("render display: %w", renderErr)
			}
			return nil
		case event := <-noteEvents:
			if event.index < 0 || event.index >= noteCount {
				continue
			}
			select {
			case visualEvents <- event:
			default:
			}
			if playErr := playNote(engine, synthNotes[event.index], envelope); playErr != nil {
				log.Printf("play %s: %v", synthNotes[event.index].name, playErr)
			}
		}
	}
}

func playNote(engine *audio.Engine, note synthNote, envelope audio.ADSR) error {
	tone, err := audio.Triangle(engine.SampleRate(), note.frequency)
	if err != nil {
		return fmt.Errorf("create tone: %w", err)
	}
	sound, err := audio.Envelope(
		&effects.Gain{Streamer: tone, Gain: -0.2},
		engine.SampleRate(),
		180*time.Millisecond,
		envelope,
	)
	if err != nil {
		return fmt.Errorf("create envelope: %w", err)
	}
	voice, err := engine.Play(sound)
	if err != nil {
		return err
	}
	go func() {
		if waitErr := voice.Wait(); waitErr != nil {
			log.Printf("play %s: %v", note.name, waitErr)
		}
	}()
	return nil
}

func renderDisplay(ctx context.Context, dsp *display.Display, events <-chan noteEvent, sampleRate int) error {
	current := visualState{latest: -1, sampleRate: sampleRate}
	renderer := newSynthRenderer()
	if err := dsp.DrawRAW(renderer.draw(current, time.Now())); err != nil {
		return err
	}

	ticker := time.NewTicker(frameInterval)
	defer ticker.Stop()
	animating := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case event := <-events:
			updated := recordVisualEvent(&current, event.index, event.pressed)
		drainEvents:
			for {
				select {
				case event = <-events:
					updated = recordVisualEvent(&current, event.index, event.pressed) || updated
				default:
					break drainEvents
				}
			}
			if !updated {
				continue
			}
			now := time.Now()
			animating = true
			if err := dsp.DrawRAW(renderer.draw(current, now)); err != nil {
				log.Printf("update display: %v", err)
			}
		case now := <-ticker.C:
			if !animating {
				continue
			}
			animating = hasActiveAnimation(current, now)
			if err := dsp.DrawRAW(renderer.draw(current, now)); err != nil {
				log.Printf("update display: %v", err)
			}
		}
	}
}

func recordVisualEvent(current *visualState, noteIndex int, now time.Time) bool {
	if noteIndex < 0 || noteIndex >= noteCount {
		return false
	}
	current.pressed[noteIndex] = now
	current.latest = noteIndex
	return true
}

func drawSynthFrame(current visualState, now time.Time) *image.RGBA {
	return newSynthRenderer().draw(current, now)
}

func newSynthRenderer() *synthRenderer {
	background := image.NewRGBA(image.Rect(0, 0, displaySize, displaySize))
	drawSynthBackground(background)
	frame := image.NewRGBA(background.Bounds())
	return &synthRenderer{
		background: background,
		frame:      frame,
		context:    gg.NewContextForRGBA(frame),
	}
}

func drawSynthBackground(canvas *image.RGBA) {
	dc := gg.NewContextForRGBA(canvas)
	background := color.RGBA{R: 7, G: 10, B: 23, A: 255}
	panel := color.RGBA{R: 14, G: 21, B: 42, A: 255}
	muted := color.RGBA{R: 90, G: 105, B: 135, A: 255}
	white := color.RGBA{R: 239, G: 244, B: 255, A: 255}

	dc.SetColor(background)
	dc.Clear()
	dc.SetLineWidth(1)
	dc.SetColor(withAlpha(muted, 24))
	for position := 0.5; position < displaySize; position += 12 {
		dc.DrawLine(position, 0, position, displaySize)
	}
	dc.Stroke()

	dc.SetColor(accentColor)
	dc.DrawRoundedRectangle(12, 10, 5, 13, 2)
	dc.Fill()
	drawText(canvas, 23, 21, white, "PIRATE SYNTH")
	drawText(canvas, 181, 21, muted, "TRI-01")

	dc.SetColor(panel)
	dc.DrawRoundedRectangle(12, 34, 216, 111, 8)
	dc.Fill()
	dc.SetLineWidth(1)
	dc.SetColor(withAlpha(muted, 32))
	for x := 28.5; x < 228; x += 24 {
		dc.DrawLine(x, 43, x, 135)
	}
	for y := 56.5; y < 136; y += 20 {
		dc.DrawLine(20, y, 220, y)
	}
	dc.Stroke()
}

func (r *synthRenderer) draw(current visualState, now time.Time) *image.RGBA {
	// The returned frame remains valid only until the next synchronous draw.
	copy(r.frame.Pix, r.background.Pix)
	canvas := r.frame
	dc := r.context
	panel := color.RGBA{R: 14, G: 21, B: 42, A: 255}
	muted := color.RGBA{R: 90, G: 105, B: 135, A: 255}
	white := color.RGBA{R: 239, G: 244, B: 255, A: 255}

	waveColor := accentColor
	pulse := 0.0
	cycles := 2.0
	status := "READY"
	if current.latest >= 0 && current.latest < len(synthNotes) {
		note := synthNotes[current.latest]
		waveColor = note.color
		pulse = notePulse(current.pressed[current.latest], now)
		cycles += float64(current.latest)
		if pulse > 0 {
			status = fmt.Sprintf("%s  %.0fHZ", note.name, note.frequency)
		}
	}
	drawText(canvas, 22, 53, muted, "OSC / TRIANGLE")
	drawTextRight(canvas, 216, 53, waveColor, status)
	drawWave(dc, waveColor, cycles, 12+18*pulse)

	for noteIndex, note := range synthNotes {
		drawPad(dc, canvas, noteIndex, note, notePulse(current.pressed[noteIndex], now), panel, muted, white)
	}
	drawText(canvas, 12, 237, muted, fmt.Sprintf("POLY %02d", noteCount))
	drawTextRight(canvas, 228, 237, accentColor, fmt.Sprintf("%.1fKHZ S32", float64(current.sampleRate)/1000))
	return canvas
}

func drawWave(dc *gg.Context, waveColor color.RGBA, cycles, amplitude float64) {
	draw := func(lineWidth float64, lineColor color.Color) {
		dc.SetLineWidth(lineWidth)
		dc.SetColor(lineColor)
		segments := int(cycles * 2)
		if segments < 2 {
			segments = 2
		}
		for point := 0; point <= segments; point++ {
			x := 20 + float64(point)*200/float64(segments)
			triangle := -1.0
			if point%2 == 1 {
				triangle = 1
			}
			y := 94 - triangle*amplitude
			if point == 0 {
				dc.MoveTo(x, y)
			} else {
				dc.LineTo(x, y)
			}
		}
		dc.Stroke()
	}
	draw(7, withAlpha(waveColor, 45))
	draw(2, waveColor)
}

func drawPad(dc *gg.Context, canvas *image.RGBA, noteIndex int, note synthNote, pulse float64, panel, muted, white color.RGBA) {
	x := float64(12 + noteIndex*55)
	y := 154.0
	base := blend(panel, note.color, 0.14+0.46*pulse)
	if pulse > 0 {
		dc.SetLineWidth(5)
		dc.SetColor(withAlpha(note.color, uint8(90*pulse)))
		dc.DrawRoundedRectangle(x-2, y-2, 52, 76, 9)
		dc.Stroke()
	}
	dc.SetColor(base)
	dc.DrawRoundedRectangle(x, y, 48, 72, 7)
	dc.Fill()
	dc.SetLineWidth(1.5)
	dc.SetColor(blend(muted, note.color, 0.65))
	dc.DrawRoundedRectangle(x, y, 48, 72, 7)
	dc.Stroke()
	dc.SetColor(note.color)
	dc.DrawRoundedRectangle(x+6, y+7, 12, 4, 2)
	dc.Fill()

	textColor := blend(white, note.color, pulse*0.35)
	drawTextCentered(canvas, int(x+24), 180, textColor, note.button)
	drawTextCentered(canvas, int(x+24), 202, textColor, note.name)
	drawTextCentered(canvas, int(x+24), 219, muted, fmt.Sprintf("%.0f", note.frequency))
}

func notePulse(pressed, now time.Time) float64 {
	if pressed.IsZero() || now.Before(pressed) {
		return 0
	}
	elapsed := now.Sub(pressed)
	if elapsed >= animationDuration {
		return 0
	}
	remaining := 1 - float64(elapsed)/float64(animationDuration)
	return remaining * remaining
}

func hasActiveAnimation(current visualState, now time.Time) bool {
	for _, pressed := range current.pressed {
		if notePulse(pressed, now) > 0 {
			return true
		}
	}
	return false
}

func drawText(canvas *image.RGBA, x, baseline int, textColor color.Color, text string) {
	drawer := font.Drawer{
		Dst:  canvas,
		Src:  image.NewUniform(textColor),
		Face: basicfont.Face7x13,
		Dot:  fixed.P(x, baseline),
	}
	drawer.DrawString(text)
}

func drawTextCentered(canvas *image.RGBA, center, baseline int, textColor color.Color, text string) {
	width := font.MeasureString(basicfont.Face7x13, text).Ceil()
	drawText(canvas, center-width/2, baseline, textColor, text)
}

func drawTextRight(canvas *image.RGBA, right, baseline int, textColor color.Color, text string) {
	width := font.MeasureString(basicfont.Face7x13, text).Ceil()
	drawText(canvas, right-width, baseline, textColor, text)
}

func blend(from, to color.RGBA, amount float64) color.RGBA {
	amount = math.Max(0, math.Min(1, amount))
	mix := func(a, b uint8) uint8 {
		return uint8(float64(a) + (float64(b)-float64(a))*amount)
	}
	return color.RGBA{R: mix(from.R, to.R), G: mix(from.G, to.G), B: mix(from.B, to.B), A: 255}
}

func withAlpha(c color.RGBA, alpha uint8) color.NRGBA {
	return color.NRGBA{R: c.R, G: c.G, B: c.B, A: alpha}
}
