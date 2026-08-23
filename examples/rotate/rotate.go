// Rotate an image pressing the 'A' hardware button
package main

import (
	"context"
	"fmt"
	"image/color"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/rubiojr/go-pirateaudio/buttons"
	"github.com/rubiojr/go-pirateaudio/display"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "Usage: %s <img-path>\n", os.Args[0])
		os.Exit(1)
	}

	dsp, err := display.Init()
	if err != nil {
		log.Fatal(err)
	}
	defer dsp.Close()

	if err := dsp.FillScreen(color.RGBA{A: 255}); err != nil {
		log.Fatal(err)
	}

	rotation := display.NO_ROTATION
	events := make(chan struct{}, 1)
	buttonA, err := buttons.OnButtonAPressed(func() {
		select {
		case events <- struct{}{}:
		default:
		}
	})
	if err != nil {
		log.Fatal(err)
	}
	defer buttonA.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-events:
			if err := drawImage(dsp, os.Args[1], rotation); err != nil {
				log.Printf("draw image: %v", err)
				continue
			}
			rotation = (rotation + 1) % 4
		}
	}
}

func drawImage(dsp *display.Display, path string, rotation display.Rotation) error {
	if err := dsp.FillScreen(color.RGBA{A: 255}); err != nil {
		return err
	}
	if err := dsp.Rotate(rotation); err != nil {
		return err
	}
	img, err := os.Open(path)
	if err != nil {
		return err
	}
	defer img.Close()
	return dsp.DrawImage(img)
}
