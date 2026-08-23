package display

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"sync"

	"github.com/rubiojr/go-pirateaudio/st7789"
	"periph.io/x/conn/v3/gpio/gpioreg"
	"periph.io/x/conn/v3/spi"
	"periph.io/x/conn/v3/spi/spireg"
	"periph.io/x/host/v3"
)

type Rotation uint8

const (
	NO_ROTATION  Rotation = 0
	ROTATION_90  Rotation = 1 // 90 degrees clockwise
	ROTATION_180 Rotation = 2
	ROTATION_270 Rotation = 3
)

type Display struct {
	port      spi.PortCloser
	dev       *st7789.Device
	closeOnce sync.Once
	closeErr  error
	stateMu   sync.RWMutex
	closed    bool
}

// Init opens and initializes the Pirate Audio display.
// Applications should keep one Display per physical panel and share it.
func Init() (*Display, error) {
	if _, err := host.Init(); err != nil {
		return nil, fmt.Errorf("display: initialize host drivers: %w", err)
	}

	port, err := spireg.Open("SPI0.1")
	if err != nil {
		return nil, fmt.Errorf("display: open SPI0.1: %w", err)
	}

	dataComm := gpioreg.ByName("GPIO9")
	backlight := gpioreg.ByName("GPIO13")
	if dataComm == nil || backlight == nil {
		_ = port.Close()
		return nil, errors.New("display: GPIO9 or GPIO13 is unavailable")
	}
	opts := st7789.DefaultOpts
	opts.Backlight = backlight
	dev, err := st7789.NewSPI(port, dataComm, &opts)
	if err != nil {
		_ = port.Close()
		return nil, fmt.Errorf("display: initialize ST7789: %w", err)
	}
	return &Display{port: port, dev: dev}, nil
}

func (d *Display) Close() error {
	if d == nil {
		return nil
	}
	d.closeOnce.Do(func() {
		d.stateMu.Lock()
		defer d.stateMu.Unlock()
		d.closed = true
		var powerErr error
		if d.dev != nil {
			powerErr = d.dev.PowerOff()
		}
		var portErr error
		if d.port != nil {
			portErr = d.port.Close()
		}
		d.closeErr = errors.Join(powerErr, portErr)
	})
	return d.closeErr
}

func (d *Display) DrawImage(reader io.Reader) error {
	return d.do(func(dev *st7789.Device) error { return dev.DrawImage(reader) })
}

func (d *Display) DrawRAW(img image.Image) error {
	return d.do(func(dev *st7789.Device) error { return dev.DrawRAW(img) })
}

func (d *Display) Rotate(rotation Rotation) error {
	return d.do(func(dev *st7789.Device) error { return dev.SetRotation(st7789.Rotation(rotation)) })
}

func (d *Display) FillScreen(c color.RGBA) error {
	return d.do(func(dev *st7789.Device) error { return dev.FillScreen(c) })
}

func (d *Display) SetPixel(x, y int16, c color.RGBA) error {
	return d.do(func(dev *st7789.Device) error { return dev.SetPixel(x, y, c) })
}

func (d *Display) InvertColors(invert bool) error {
	return d.do(func(dev *st7789.Device) error { return dev.InvertColors(invert) })
}

// PowerOff puts the panel to sleep and disables its backlight.
func (d *Display) PowerOff() error {
	return d.do(func(dev *st7789.Device) error { return dev.PowerOff() })
}

// PowerOn wakes the panel and enables its backlight.
func (d *Display) PowerOn() error {
	return d.do(func(dev *st7789.Device) error { return dev.PowerOn() })
}

func (d *Display) do(operation func(*st7789.Device) error) error {
	if d == nil || d.dev == nil {
		return errors.New("display: not initialized")
	}
	d.stateMu.RLock()
	defer d.stateMu.RUnlock()
	if d.closed {
		return errors.New("display: closed")
	}
	return operation(d.dev)
}
