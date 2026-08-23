package main

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/fogleman/gg"
	"github.com/rubiojr/go-pirateaudio/buttons"
	"github.com/rubiojr/go-pirateaudio/display"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

const displaySize = 240

type action uint8

const (
	nextPalette action = iota
	moreShapes
	rotate
	invert
)

type state struct {
	palette  int
	shapes   int
	rotation display.Rotation
	inverted bool
}

type palette struct {
	background color.RGBA
	primary    color.RGBA
	accent     color.RGBA
	text       color.RGBA
}

var palettes = []palette{
	{color.RGBA{R: 12, G: 18, B: 32, A: 255}, color.RGBA{R: 255, G: 77, B: 109, A: 255}, color.RGBA{R: 255, G: 209, B: 102, A: 255}, color.RGBA{R: 246, G: 247, B: 251, A: 255}},
	{color.RGBA{R: 239, G: 231, B: 213, A: 255}, color.RGBA{R: 31, G: 122, B: 140, A: 255}, color.RGBA{R: 191, G: 59, B: 44, A: 255}, color.RGBA{R: 26, G: 30, B: 35, A: 255}},
	{color.RGBA{R: 27, G: 10, B: 46, A: 255}, color.RGBA{R: 52, G: 211, B: 153, A: 255}, color.RGBA{R: 167, G: 139, B: 250, A: 255}, color.RGBA{R: 250, G: 250, B: 250, A: 255}},
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dsp, err := display.Init()
	if err != nil {
		return err
	}
	defer dsp.Close()

	events := make(chan action, 8)
	registrations := []struct {
		register func(func(), ...buttons.Option) (*buttons.Button, error)
		action   action
	}{
		{buttons.OnButtonAPressed, nextPalette},
		{buttons.OnButtonBPressed, moreShapes},
		{buttons.OnButtonXPressed, rotate},
		{buttons.OnButtonYPressed, invert},
	}
	for _, registration := range registrations {
		action := registration.action
		button, err := registration.register(func() {
			select {
			case events <- action:
			default:
			}
		})
		if err != nil {
			return err
		}
		defer button.Close()
	}

	current := state{shapes: 4, rotation: display.ROTATION_270}
	if err := draw(dsp, current); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case event := <-events:
			if err := handleAction(dsp, &current, event); err != nil {
				log.Printf("update display: %v", err)
			}
		}
	}
}

func handleAction(dsp *display.Display, current *state, event action) error {
	switch event {
	case nextPalette:
		current.palette = (current.palette + 1) % len(palettes)
	case moreShapes:
		current.shapes++
		if current.shapes > 8 {
			current.shapes = 3
		}
	case rotate:
		current.rotation = (current.rotation + 1) % 4
		if err := dsp.Rotate(current.rotation); err != nil {
			return err
		}
	case invert:
		current.inverted = !current.inverted
		if err := dsp.InvertColors(current.inverted); err != nil {
			return err
		}
	}
	return draw(dsp, *current)
}

func draw(dsp *display.Display, current state) error {
	colors := palettes[current.palette]
	canvas := image.NewRGBA(image.Rect(0, 0, displaySize, displaySize))
	dc := gg.NewContextForRGBA(canvas)
	dc.SetColor(colors.background)
	dc.Clear()

	dc.SetLineWidth(1)
	dc.SetColor(withAlpha(colors.primary, 55))
	for position := 0.5; position < displaySize; position += 20 {
		dc.DrawLine(position, 0, position, displaySize)
		dc.DrawLine(0, position, displaySize, position)
	}
	dc.Stroke()

	center := float64(displaySize) / 2
	for ring := current.shapes; ring > 0; ring-- {
		radius := float64(15 + ring*10)
		if ring%2 == 0 {
			dc.SetColor(colors.primary)
		} else {
			dc.SetColor(colors.accent)
		}
		dc.SetLineWidth(float64(2 + ring%3))
		dc.DrawCircle(center, center-8, radius)
		dc.Stroke()
	}

	dc.SetColor(colors.accent)
	dc.DrawRectangle(24, 27, 38, 12)
	dc.Fill()
	dc.SetColor(colors.primary)
	dc.MoveTo(178, 27)
	dc.LineTo(216, 27)
	dc.LineTo(197, 43)
	dc.ClosePath()
	dc.Fill()

	drawer := font.Drawer{
		Dst:  canvas,
		Src:  image.NewUniform(colors.text),
		Face: basicfont.Face7x13,
		Dot:  fixed.P(15, 18),
	}
	drawer.DrawString("PIRATE AUDIO // GO")
	drawer.Dot = fixed.P(15, 211)
	drawer.DrawString("A COLOR   B SHAPES")
	drawer.Dot = fixed.P(15, 228)
	drawer.DrawString("X ROTATE  Y INVERT")
	drawer.Dot = fixed.P(82, 121)
	drawer.DrawString(fmt.Sprintf("%d / %d", current.palette+1, current.shapes))

	return dsp.DrawRAW(canvas)
}

func withAlpha(c color.RGBA, alpha uint8) color.NRGBA {
	return color.NRGBA{R: c.R, G: c.G, B: c.B, A: alpha}
}
