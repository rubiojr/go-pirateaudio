// Display a rotated image the display
package main

import (
	"image/color"
	"log"
	"os"
	"path/filepath"

	"github.com/rubiojr/go-pirateaudio/display"
)

func main() {
	dsp, err := display.Init()
	if err != nil {
		panic(err)
	}
	defer dsp.Close()

	// Set the screen color to white
	dsp.FillScreen(color.RGBA{R: 0, G: 0, B: 0, A: 0})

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
	dsp.Rotate(display.ROTATION_180)
	dsp.DrawImage(img)
}
