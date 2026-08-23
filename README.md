## Pirate Audio Go Module

Go module to control Pimoroni's Pirate Audio LCD and buttons.

⚠️   Highly Experimental, API subject to change, may set your device on fire ⚠️ 

![gadget.jpg](gadget.jpg)

## Raspberry Pi OS setup

The display uses SPI0 with chip select 1 (`/dev/spidev0.1`). Enable SPI and
reboot before running the examples:

```shell
sudo raspi-config nonint do_spi 0
sudo reboot
```

After reboot, verify that the required device exists:

```shell
ls -l /dev/spidev0.1
```

If configuring SPI manually, add `dtparam=spi=on` to
`/boot/firmware/config.txt` on current Raspberry Pi OS releases, or
`/boot/config.txt` on older releases. See the
[official Pirate Audio repository](https://github.com/pimoroni/pirate-audio)
for the remaining hardware configuration.

The `textview` package loads Roboto Medium or falls back to DejaVu Sans Mono
and DejaVu Sans. Install the packages that provide those fonts on Raspberry Pi
OS:

```shell
sudo apt update
sudo apt install fonts-roboto-unhinted fonts-dejavu-core
```

Alternatively, set `textview.Options.FontPath` to another TrueType font file.

## ST7789

The driver package for the 240x240px [Pirate Audio display](https://shop.pimoroni.com/products/pirate-audio-headphone-amp).

The controller and drawing logic is adapted from the current
[TinyGo ST7789 driver](https://github.com/tinygo-org/drivers/tree/release/st7789)
for mainline Go and [periph.io](https://periph.io). Initialization and wiring use
Pimoroni's Pirate Audio defaults.

Also used the [Python driver](https://github.com/pimoroni/st7789-python) by [Philip Howard](https://github.com/Gadgetoid) as a reference.

### Drawing an image on the display

```Go
// Display a rotated image the display
package main

import (
	"fmt"
	"image/color"
	"log"
	"os"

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

	// Set the screen color to white
	if err := dsp.FillScreen(color.RGBA{R: 255, G: 255, B: 255, A: 255}); err != nil {
		log.Fatal(err)
	}

	img, err := os.Open(os.Args[1])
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
}
```

### Interactive graphics demo

The interactive example draws a geometric dashboard and uses all four buttons:

- A changes the color palette.
- B changes the number of shapes.
- X rotates the display.
- Y toggles display inversion.

```shell
go run ./examples/interactive
```

Button callbacks only enqueue input; drawing remains serialized in the main
event loop.

### Controlling the hardware buttons (A,B,X,Y)

Button registrations locate their `GPIO<n>` line across the available GPIO
chips, which supports both pre-Pi 5 and Pi 5 layouts. On systems without named
GPIO lines, pass `buttons.WithChip("gpiochip0")` (or the appropriate chip).
Hardware debounce defaults to 100 ms; use `buttons.WithDebounce(0)` to disable
it. Kernels using GPIO uAPI v1 automatically fall back to no debounce.

```Go
package main

import (
	"fmt"
	"log"

	"github.com/rubiojr/go-pirateaudio/buttons"
)

func main() {
	buttonA, err := buttons.OnButtonAPressed(func() {
		fmt.Println("Yo Dawg, A pressed")
	})
	if err != nil {
		log.Fatal(err)
	}
	defer buttonA.Close()

	buttonX, err := buttons.OnButtonXPressed(func() {
		fmt.Println("Yo Dawg, X pressed")
	})
	if err != nil {
		log.Fatal(err)
	}
	defer buttonX.Close()

	buttonY, err := buttons.OnButtonYPressed(func() {
		fmt.Println("Yo Dawg, Y pressed")
	})
	if err != nil {
		log.Fatal(err)
	}
	defer buttonY.Close()

	buttonB, err := buttons.OnButtonBPressed(func() {
		fmt.Println("Yo Dawg, B pressed")
	})
	if err != nil {
		log.Fatal(err)
	}
	defer buttonB.Close()

	select {}
}
```

### Combining HW buttons and image display

![](images/rotate.gif)

The rotate example redraws an image whenever A is pressed:

```shell
go run ./examples/rotate path/to/240x240.png
```

### Drawing text

![](docs/images/matrix.gif)

```Go
package main

import (
	"log"
	"time"

	"github.com/rubiojr/go-pirateaudio/textview"
)

func main() {
	opts := textview.DefaultOpts
	opts.FontSize = 20
	opts.FGColor = textview.GREEN
	tv, err := textview.OpenWithOptions(opts)
	if err != nil {
		log.Fatal(err)
	}
	defer tv.Close()
	if err := tv.Draw(""); err != nil {
		log.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	if err := tv.DrawChars("Wake up, Neo..."); err != nil {
		log.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	if err := tv.DrawChars("The Matrix has you..."); err != nil {
		log.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	if err := tv.DrawChars("Follow the white rabbit."); err != nil {
		log.Fatal(err)
	}
}
```
