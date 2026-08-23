package st7789

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"sync"
	"time"

	"periph.io/x/conn/v3"
	"periph.io/x/conn/v3/gpio"
	"periph.io/x/conn/v3/physic"
	"periph.io/x/conn/v3/spi"
)

const defaultTransferSize = 4096
const maxEncodedImageSize = 16 << 20

// DefaultOpts contains the Pirate Audio display defaults.
var DefaultOpts = Opts{
	Width:     240,
	Height:    240,
	Rotation:  ROTATION_270,
	SPIClock:  physic.Frequency(SPI_CLOCK_HZ) * physic.Hertz,
	Inversion: true,
}

// Opts defines the display configuration.
type Opts struct {
	Width        int16
	Height       int16
	Rotation     Rotation
	RowOffset    int16
	ColumnOffset int16
	SPIClock     physic.Frequency
	Backlight    gpio.PinOut
	BGR          bool
	Inversion    bool
}

// Device controls an ST7789 display over SPI.
type Device struct {
	mu sync.Mutex

	conn      conn.Conn
	dataComm  gpio.PinOut
	backlight gpio.PinOut
	rect      image.Rectangle

	rotation     Rotation
	width        int16
	height       int16
	rowOffset    int16
	columnOffset int16
	isBGR        bool
	sleep        func(time.Duration)
	// conn.Tx consumes transfer synchronously before this buffer is reused.
	transfer []byte
}

// NewSPI connects and initializes an ST7789 display.
func NewSPI(port spi.Port, dataComm gpio.PinOut, opts *Opts) (*Device, error) {
	if port == nil {
		return nil, errors.New("st7789: SPI port is nil")
	}
	if !validPin(dataComm) {
		return nil, errors.New("st7789: data/command pin is unavailable")
	}

	cfg := DefaultOpts
	if opts != nil {
		cfg = *opts
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("st7789: width and height must be positive")
	}
	if cfg.Width > 240 || cfg.Height > 320 || cfg.ColumnOffset < 0 || cfg.RowOffset < 0 ||
		int(cfg.ColumnOffset)+int(cfg.Width) > 240 || int(cfg.RowOffset)+int(cfg.Height) > 320 {
		return nil, errors.New("st7789: dimensions or offsets exceed controller RAM")
	}
	if cfg.SPIClock <= 0 {
		cfg.SPIClock = physic.Frequency(SPI_CLOCK_HZ) * physic.Hertz
	}

	connection, err := port.Connect(cfg.SPIClock, spi.Mode0, 8)
	if err != nil {
		return nil, fmt.Errorf("st7789: connect SPI: %w", err)
	}
	return newST7789Device(connection, dataComm, cfg, time.Sleep)
}

func newST7789Device(connection conn.Conn, dataComm gpio.PinOut, cfg Opts, sleep func(time.Duration)) (*Device, error) {
	if connection == nil {
		return nil, errors.New("st7789: SPI connection is nil")
	}
	if !validPin(dataComm) {
		return nil, errors.New("st7789: data/command pin is unavailable")
	}
	if sleep == nil {
		sleep = time.Sleep
	}

	d := &Device{
		conn:         connection,
		dataComm:     dataComm,
		backlight:    cfg.Backlight,
		rotation:     cfg.Rotation % 4,
		width:        cfg.Width,
		height:       cfg.Height,
		rowOffset:    cfg.RowOffset,
		columnOffset: cfg.ColumnOffset,
		isBGR:        cfg.BGR,
		sleep:        sleep,
	}
	d.updateBoundsLocked()

	if err := d.dataComm.Out(gpio.Low); err != nil {
		return nil, fmt.Errorf("st7789: configure data/command pin: %w", err)
	}
	if validPin(d.backlight) {
		if err := d.backlight.Out(gpio.Low); err != nil {
			return nil, fmt.Errorf("st7789: disable backlight: %w", err)
		}
	}

	if err := d.initializeLocked(cfg.Inversion); err != nil {
		return nil, err
	}
	if validPin(d.backlight) {
		if err := d.backlight.Out(gpio.High); err != nil {
			return nil, fmt.Errorf("st7789: enable backlight: %w", err)
		}
	}
	return d, nil
}

func validPin(pin gpio.PinOut) bool {
	return pin != nil && pin != gpio.INVALID
}

func (d *Device) initializeLocked(inversion bool) error {
	if err := d.sendCommandLocked(SWRESET, nil); err != nil {
		return err
	}
	d.sleep(150 * time.Millisecond)

	commands := []struct {
		command byte
		data    []byte
	}{
		{PORCTRL, defaultPorchControl()},
		{COLMOD, []byte{COLMOD_RGB_65K | COLMOD_CTRL_65K}},
		{GCTRL, []byte{defaultGateControl()}},
		{VCOMS, []byte{defaultVCOMSOffsetSet()}},
		{LCMCTRL, []byte{LCMCTRL_XBGR | LCMCTRL_XMH | LCMCTRL_XMV}},
		{VDVVRHEN, []byte{VDVVRHEN_CMDEN_WRITE}},
		{VRHS, []byte{defaultVRHSet()}},
		{VDVS, []byte{defaultVDVSet()}},
		{PWCTRL1, defaultPowerCtrl()},
		{FRCTRL2, []byte{FRAMERATE_60}},
		{PVGAMCTRL, defaultPositiveGammaCtrl()},
		{NVGAMCTRL, defaultNegativeGammaCtrl()},
	}
	for _, command := range commands {
		if err := d.sendCommandLocked(command.command, command.data); err != nil {
			return err
		}
	}
	if err := d.setMemoryAccessLocked(); err != nil {
		return err
	}
	if inversion {
		if err := d.sendCommandLocked(INVON, nil); err != nil {
			return err
		}
	} else if err := d.sendCommandLocked(INVOFF, nil); err != nil {
		return err
	}
	if err := d.sendCommandLocked(SLPOUT, nil); err != nil {
		return err
	}
	d.sleep(120 * time.Millisecond)
	if err := d.sendCommandLocked(NORON, nil); err != nil {
		return err
	}
	if err := d.sendCommandLocked(DISPON, nil); err != nil {
		return err
	}
	d.sleep(100 * time.Millisecond)
	return nil
}

func (d *Device) String() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return fmt.Sprintf("st7789.Device{%s, %s, %s}", d.conn, d.dataComm, d.rect.Max)
}

// Bounds returns the logical display bounds.
func (d *Device) Bounds() image.Rectangle {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.rect
}

// Size returns the logical display dimensions for the current rotation.
func (d *Device) Size() (int16, int16) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sizeLocked()
}

func (d *Device) sizeLocked() (int16, int16) {
	if d.rotation == ROTATION_NONE || d.rotation == ROTATION_180 {
		return d.width, d.height
	}
	return d.height, d.width
}

func (d *Device) updateBoundsLocked() {
	width, height := d.sizeLocked()
	d.rect = image.Rect(0, 0, int(width), int(height))
}

// PixelCount returns the number of visible pixels.
func (d *Device) PixelCount() uint32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return uint32(d.width) * uint32(d.height)
}

func (d *Device) setWindowLocked(x, y, width, height int16) error {
	x, y, width, height = d.transformRectangleLocked(x, y, width, height)
	x += d.columnOffset
	y += d.rowOffset
	x1 := x + width - 1
	y1 := y + height - 1
	if err := d.sendCommandLocked(CASET, []byte{byte(x >> 8), byte(x), byte(x1 >> 8), byte(x1)}); err != nil {
		return err
	}
	if err := d.sendCommandLocked(RASET, []byte{byte(y >> 8), byte(y), byte(y1 >> 8), byte(y1)}); err != nil {
		return err
	}
	return d.sendCommandLocked(RAMWR, nil)
}

// FillRectangle fills a rectangle with one color.
func (d *Device) FillRectangle(x, y, width, height int16, c color.RGBA) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validateRectangleLocked(x, y, width, height); err != nil {
		return err
	}
	if err := d.setWindowLocked(x, y, width, height); err != nil {
		return err
	}

	return d.writeColorLocked(int(width)*int(height), RGBATo565(c))
}

func (d *Device) validateRectangleLocked(x, y, width, height int16) error {
	displayWidth, displayHeight := d.sizeLocked()
	if x < 0 || y < 0 || width <= 0 || height <= 0 ||
		x >= displayWidth || int(x)+int(width) > int(displayWidth) ||
		y >= displayHeight || int(y)+int(height) > int(displayHeight) {
		return errors.New("st7789: rectangle coordinates outside display area")
	}
	return nil
}

// SetPixel sets one display pixel.
func (d *Device) SetPixel(x, y int16, c color.RGBA) error {
	return d.FillRectangle(x, y, 1, 1, c)
}

// FillScreen fills the logical display with one color.
func (d *Device) FillScreen(c color.RGBA) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	width, height := d.sizeLocked()
	if err := d.setWindowLocked(0, 0, width, height); err != nil {
		return err
	}
	return d.writeColorLocked(int(width)*int(height), RGBATo565(c))
}

// DrawFastVLine draws a vertical line.
func (d *Device) DrawFastVLine(x, y0, y1 int16, c color.RGBA) error {
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	return d.FillRectangle(x, y0, 1, y1-y0+1, c)
}

// DrawFastHLine draws a horizontal line.
func (d *Device) DrawFastHLine(x0, x1, y int16, c color.RGBA) error {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	return d.FillRectangle(x0, y, x1-x0+1, 1, c)
}

// DrawImage decodes and draws a full-screen image.
func (d *Device) DrawImage(reader io.Reader) error {
	encoded, err := io.ReadAll(io.LimitReader(reader, maxEncodedImageSize+1))
	if err != nil {
		return fmt.Errorf("st7789: read image: %w", err)
	}
	if len(encoded) > maxEncodedImageSize {
		return fmt.Errorf("st7789: encoded image exceeds %d bytes", maxEncodedImageSize)
	}
	configuration, _, err := image.DecodeConfig(bytes.NewReader(encoded))
	if err != nil {
		return fmt.Errorf("st7789: decode image configuration: %w", err)
	}
	width, height := d.Size()
	if configuration.Width != int(width) || configuration.Height != int(height) {
		return fmt.Errorf("st7789: image is %dx%d, display is %dx%d", configuration.Width, configuration.Height, width, height)
	}
	img, _, err := image.Decode(bytes.NewReader(encoded))
	if err != nil {
		return fmt.Errorf("st7789: decode image: %w", err)
	}
	return d.DrawRAW(img)
}

// DrawRAW draws an image matching the logical display dimensions.
func (d *Device) DrawRAW(img image.Image) error {
	if img == nil {
		return errors.New("st7789: image is nil")
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	width, height := d.sizeLocked()
	bounds := img.Bounds()
	if bounds.Dx() != int(width) || bounds.Dy() != int(height) {
		return fmt.Errorf("st7789: image is %dx%d, display is %dx%d", bounds.Dx(), bounds.Dy(), width, height)
	}
	if err := d.setWindowLocked(0, 0, width, height); err != nil {
		return err
	}

	bufferSize := max(d.transferSizeLocked(), 2)
	if cap(d.transfer) < bufferSize {
		d.transfer = make([]byte, 0, bufferSize)
	}
	data := d.transfer[:0:bufferSize]
	if rgba, ok := img.(*image.RGBA); ok {
		for y := 0; y < int(d.height); y++ {
			for x := 0; x < int(d.width); x++ {
				sourceX, sourceY := d.sourcePointLocked(x, y)
				value := RGBATo565(rgba.RGBAAt(bounds.Min.X+sourceX, bounds.Min.Y+sourceY))
				data = append(data, byte(value>>8), byte(value))
				if len(data) == cap(data) {
					if err := d.writeDataLocked(data); err != nil {
						return err
					}
					data = data[:0]
				}
			}
		}
		return d.writeDataLocked(data)
	}
	for y := 0; y < int(d.height); y++ {
		for x := 0; x < int(d.width); x++ {
			sourceX, sourceY := d.sourcePointLocked(x, y)
			pixel := color.RGBAModel.Convert(img.At(bounds.Min.X+sourceX, bounds.Min.Y+sourceY)).(color.RGBA)
			value := RGBATo565(pixel)
			data = append(data, byte(value>>8), byte(value))
			if len(data) == cap(data) {
				if err := d.writeDataLocked(data); err != nil {
					return err
				}
				data = data[:0]
			}
		}
	}
	return d.writeDataLocked(data)
}

// DrawRGB565 writes a big-endian RGB565 rectangle atomically.
func (d *Device) DrawRGB565(x, y, width, height int16, data []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validateRectangleLocked(x, y, width, height); err != nil {
		return err
	}
	want := int(width) * int(height) * 2
	if len(data) != want {
		return fmt.Errorf("st7789: RGB565 data has %d bytes, want %d", len(data), want)
	}
	if err := d.setWindowLocked(x, y, width, height); err != nil {
		return err
	}
	return d.writeDataLocked(d.rotateRGB565Locked(width, height, data))
}

func (d *Device) transformRectangleLocked(x, y, width, height int16) (int16, int16, int16, int16) {
	switch d.rotation {
	case ROTATION_90:
		return d.width - y - height, x, height, width
	case ROTATION_180:
		return d.width - x - width, d.height - y - height, width, height
	case ROTATION_270:
		return y, d.height - x - width, height, width
	default:
		return x, y, width, height
	}
}

func (d *Device) sourcePointLocked(x, y int) (int, int) {
	switch d.rotation {
	case ROTATION_90:
		return y, int(d.width) - 1 - x
	case ROTATION_180:
		return int(d.width) - 1 - x, int(d.height) - 1 - y
	case ROTATION_270:
		return int(d.height) - 1 - y, x
	default:
		return x, y
	}
}

func (d *Device) rotateRGB565Locked(width, height int16, data []byte) []byte {
	if d.rotation == ROTATION_NONE {
		return data
	}
	rotated := make([]byte, len(data))
	for sourceY := range height {
		for sourceX := range width {
			var destinationX, destinationY, destinationWidth int16
			switch d.rotation {
			case ROTATION_90:
				destinationX, destinationY, destinationWidth = height-1-sourceY, sourceX, height
			case ROTATION_180:
				destinationX, destinationY, destinationWidth = width-1-sourceX, height-1-sourceY, width
			case ROTATION_270:
				destinationX, destinationY, destinationWidth = sourceY, width-1-sourceX, height
			}
			source := (int(sourceY)*int(width) + int(sourceX)) * 2
			destination := (int(destinationY)*int(destinationWidth) + int(destinationX)) * 2
			copy(rotated[destination:destination+2], data[source:source+2])
		}
	}
	return rotated
}

// SetRotation changes the display rotation clockwise.
func (d *Device) SetRotation(rotation Rotation) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.rotation = rotation % 4
	d.updateBoundsLocked()
	return nil
}

func (d *Device) setMemoryAccessLocked() error {
	// Pimoroni uses this fixed orientation and rotates source pixels in software.
	madctl := byte(MADCTL_MX_RL | MADCTL_MV_REV | MADCTL_ML_BT)
	if d.isBGR {
		madctl |= MADCTL_BGR
	}
	return d.sendCommandLocked(MADCTL, []byte{madctl})
}

// IsBGR changes the display color order and reapplies the current rotation.
func (d *Device) IsBGR(bgr bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.isBGR = bgr
	return d.setMemoryAccessLocked()
}

// InvertColors enables or disables display inversion.
func (d *Device) InvertColors(invert bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if invert {
		return d.sendCommandLocked(INVON, nil)
	}
	return d.sendCommandLocked(INVOFF, nil)
}

// Invert is retained as an alias for InvertColors.
// Deprecated: use InvertColors.
func (d *Device) Invert(blackOnWhite bool) error {
	return d.InvertColors(blackOnWhite)
}

// PowerOff turns off the panel and backlight while retaining display RAM.
func (d *Device) PowerOff() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if validPin(d.backlight) {
		if err := d.backlight.Out(gpio.Low); err != nil {
			return fmt.Errorf("st7789: disable backlight: %w", err)
		}
	}
	if err := d.sendCommandLocked(DISPOFF, nil); err != nil {
		return err
	}
	if err := d.sendCommandLocked(SLPIN, nil); err != nil {
		return err
	}
	d.sleep(5 * time.Millisecond)
	return nil
}

// PowerOn wakes the panel and enables the backlight.
func (d *Device) PowerOn() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.sendCommandLocked(SLPOUT, nil); err != nil {
		return err
	}
	d.sleep(120 * time.Millisecond)
	if err := d.sendCommandLocked(DISPON, nil); err != nil {
		return err
	}
	if validPin(d.backlight) {
		if err := d.backlight.Out(gpio.High); err != nil {
			return fmt.Errorf("st7789: enable backlight: %w", err)
		}
	}
	return nil
}

func (d *Device) sendCommandLocked(command byte, data []byte) error {
	if err := d.dataComm.Out(gpio.Low); err != nil {
		return fmt.Errorf("st7789: select command mode: %w", err)
	}
	if err := d.conn.Tx([]byte{command}, nil); err != nil {
		return fmt.Errorf("st7789: command 0x%02x: %w", command, err)
	}
	if len(data) == 0 {
		return nil
	}
	if err := d.dataComm.Out(gpio.High); err != nil {
		return fmt.Errorf("st7789: select data mode: %w", err)
	}
	if err := d.conn.Tx(data, nil); err != nil {
		return fmt.Errorf("st7789: data for command 0x%02x: %w", command, err)
	}
	return nil
}

func (d *Device) writeColorLocked(count int, pixel uint16) error {
	maximum := max(d.transferSizeLocked()/2, 1)
	chunkPixels := min(count, maximum)
	data := make([]byte, chunkPixels*2)
	for i := 0; i < len(data); i += 2 {
		data[i] = byte(pixel >> 8)
		data[i+1] = byte(pixel)
	}
	for count > 0 {
		pixels := min(chunkPixels, count)
		if err := d.writeDataLocked(data[:pixels*2]); err != nil {
			return err
		}
		count -= pixels
	}
	return nil
}

func (d *Device) writeDataLocked(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if err := d.dataComm.Out(gpio.High); err != nil {
		return fmt.Errorf("st7789: select data mode: %w", err)
	}
	chunkSize := d.transferSizeLocked()
	for start := 0; start < len(data); start += chunkSize {
		end := min(start+chunkSize, len(data))
		if err := d.conn.Tx(data[start:end], nil); err != nil {
			return fmt.Errorf("st7789: send data at byte %d: %w", start, err)
		}
	}
	return nil
}

func (d *Device) transferSizeLocked() int {
	chunkSize := defaultTransferSize
	if limits, ok := d.conn.(conn.Limits); ok {
		if maximum := limits.MaxTxSize(); maximum > 0 && maximum < chunkSize {
			chunkSize = maximum
		}
	}
	if chunkSize > 1 && chunkSize%2 != 0 {
		chunkSize--
	}
	if chunkSize <= 0 {
		chunkSize = 1
	}
	return chunkSize
}

// RGBATo565 converts an RGBA color to RGB565.
func RGBATo565(c color.RGBA) uint16 {
	return uint16(c.R&0xF8)<<8 | uint16(c.G&0xFC)<<3 | uint16(c.B)>>3
}
