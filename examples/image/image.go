// Display a rotated image the display
package main

import (
	"image/color"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/rubiojr/go-pirateaudio/display"
)

func main() {
	dsp, err := display.Init()
	if err != nil {
		log.Fatal(err)
	}
	defer dsp.Close()

	// Set the screen color to white
	if err := dsp.FillScreen(color.RGBA{R: 255, G: 255, B: 255, A: 255}); err != nil {
		log.Fatal(err)
	}

	path, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	img, err := os.Open(filepath.Join(path, "logo.png"))
	if err != nil {
		log.Fatal(err)
	}
	defer img.Close()

	// Rotate before pushing pixels, so the image appears rotated
	if err := dsp.Rotate(display.ROTATION_270); err != nil {
		log.Fatal(err)
	}
	if err := dsp.DrawImage(img); err != nil {
		log.Fatal(err)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	<-stop
}
