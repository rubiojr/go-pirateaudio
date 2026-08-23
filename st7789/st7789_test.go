package st7789

import (
	"errors"
	"image"
	"image/color"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"periph.io/x/conn/v3"
	"periph.io/x/conn/v3/gpio"
	"periph.io/x/conn/v3/gpio/gpiotest"
	"periph.io/x/conn/v3/physic"
	"periph.io/x/conn/v3/spi"
)

type spiWrite struct {
	dataMode bool
	data     []byte
}

type recordingConn struct {
	mu     sync.Mutex
	dc     *gpiotest.Pin
	writes []spiWrite
	failAt int
	maxTx  int
}

type discardConn struct{}

func (discardConn) String() string               { return "discard SPI" }
func (discardConn) Duplex() conn.Duplex          { return conn.Full }
func (discardConn) Tx([]byte, []byte) error      { return nil }
func (discardConn) TxPackets([]spi.Packet) error { return nil }
func (discardConn) MaxTxSize() int               { return defaultTransferSize }

func (c *recordingConn) String() string {
	return "recording SPI"
}

func (c *recordingConn) Duplex() conn.Duplex {
	return conn.Full
}

func (c *recordingConn) Tx(write, read []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failAt > 0 && len(c.writes)+1 == c.failAt {
		return errors.New("SPI failure")
	}
	data := append([]byte(nil), write...)
	c.writes = append(c.writes, spiWrite{dataMode: c.dc.Read() == gpio.High, data: data})
	return nil
}

func (c *recordingConn) TxPackets(packets []spi.Packet) error {
	for _, packet := range packets {
		if err := c.Tx(packet.W, packet.R); err != nil {
			return err
		}
	}
	return nil
}

func (c *recordingConn) MaxTxSize() int {
	return c.maxTx
}

func (c *recordingConn) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes = nil
	c.failAt = 0
}

func newTestDevice(t *testing.T, cfg Opts) (*Device, *recordingConn, *gpiotest.Pin) {
	t.Helper()
	dc := &gpiotest.Pin{N: "dc"}
	backlight := &gpiotest.Pin{N: "backlight"}
	cfg.Backlight = backlight
	connection := &recordingConn{dc: dc}
	device, err := newST7789Device(connection, dc, cfg, func(time.Duration) {})
	require.NoError(t, err)
	connection.reset()
	return device, connection, backlight
}

func TestInitializationUsesPirateAudioSequence(t *testing.T) {
	assert.Equal(t, 16*physic.MegaHertz, DefaultOpts.SPIClock)
	assert.Equal(t, ROTATION_270, DefaultOpts.Rotation)

	dc := &gpiotest.Pin{N: "dc"}
	backlight := &gpiotest.Pin{N: "backlight"}
	connection := &recordingConn{dc: dc}
	cfg := DefaultOpts
	cfg.Backlight = backlight

	_, err := newST7789Device(connection, dc, cfg, func(time.Duration) {})
	require.NoError(t, err)
	assert.Equal(t, gpio.High, backlight.Read())

	commands := commandBytes(connection.writes)
	assert.Equal(t, byte(SWRESET), commands[0])
	assert.Contains(t, commands, byte(COLMOD))
	assert.Contains(t, commands, byte(MADCTL))
	assert.Contains(t, commands, byte(INVON))
	assert.Contains(t, commands, byte(SLPOUT))
	assert.Contains(t, commands, byte(NORON))
	assert.Equal(t, byte(DISPON), commands[len(commands)-1])
	assertCommandData(t, connection.writes, COLMOD, []byte{0x55})
	assertCommandData(t, connection.writes, MADCTL, []byte{0x70})
}

func TestFillRectangleFramesAndEncodesPixels(t *testing.T) {
	device, connection, _ := newTestDevice(t, Opts{Width: 4, Height: 4})

	err := device.FillRectangle(1, 2, 2, 2, color.RGBA{R: 255, A: 255})
	require.NoError(t, err)
	require.Len(t, connection.writes, 6)
	assert.Equal(t, spiWrite{data: []byte{CASET}}, connection.writes[0])
	assert.Equal(t, spiWrite{dataMode: true, data: []byte{0, 1, 0, 2}}, connection.writes[1])
	assert.Equal(t, spiWrite{data: []byte{RASET}}, connection.writes[2])
	assert.Equal(t, spiWrite{dataMode: true, data: []byte{0, 2, 0, 3}}, connection.writes[3])
	assert.Equal(t, spiWrite{data: []byte{RAMWR}}, connection.writes[4])
	assert.Equal(t, spiWrite{dataMode: true, data: []byte{0xF8, 0x00, 0xF8, 0x00, 0xF8, 0x00, 0xF8, 0x00}}, connection.writes[5])
}

func TestDrawRAWSupportsNonZeroBoundsAndFinalChunk(t *testing.T) {
	paths := []struct {
		name  string
		image func(*image.RGBA) image.Image
	}{
		{name: "RGBA", image: func(img *image.RGBA) image.Image { return img }},
		{name: "generic", image: func(img *image.RGBA) image.Image { return struct{ image.Image }{img} }},
	}
	for _, path := range paths {
		t.Run(path.name, func(t *testing.T) {
			device, connection, _ := newTestDevice(t, Opts{Width: 50, Height: 50})
			img := image.NewRGBA(image.Rect(5, 7, 55, 57))
			img.SetRGBA(5, 7, color.RGBA{R: 255, A: 255})
			img.SetRGBA(54, 56, color.RGBA{B: 255, A: 255})

			require.NoError(t, device.DrawRAW(path.image(img)))
			require.Len(t, connection.writes, 7)
			assert.Len(t, connection.writes[5].data, 4096)
			assert.Len(t, connection.writes[6].data, 904)
			assert.Equal(t, []byte{0xF8, 0x00}, connection.writes[5].data[:2])
			assert.Equal(t, []byte{0x00, 0x1F}, connection.writes[6].data[902:])
		})
	}
}

func TestSetRotationUpdatesBounds(t *testing.T) {
	device, connection, _ := newTestDevice(t, Opts{Width: 2, Height: 3})

	require.NoError(t, device.SetRotation(ROTATION_90))
	width, height := device.Size()
	assert.Equal(t, int16(3), width)
	assert.Equal(t, int16(2), height)
	assert.Equal(t, image.Rect(0, 0, 3, 2), device.Bounds())
	assert.Empty(t, connection.writes)
}

func TestRotationTransformsWindowWithoutTranslation(t *testing.T) {
	device, connection, _ := newTestDevice(t, Opts{Width: 4, Height: 4})

	require.NoError(t, device.SetRotation(ROTATION_270))
	require.NoError(t, device.SetPixel(0, 0, color.RGBA{A: 255}))
	assertCommandData(t, connection.writes, CASET, []byte{0, 0, 0, 0})
	assertCommandData(t, connection.writes, RASET, []byte{0, 3, 0, 3})
}

func TestDrawRAWRotatesCounterClockwise(t *testing.T) {
	device, connection, _ := newTestDevice(t, Opts{Width: 2, Height: 2, Rotation: ROTATION_270})
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	img.SetRGBA(1, 0, color.RGBA{G: 255, A: 255})
	img.SetRGBA(0, 1, color.RGBA{B: 255, A: 255})
	img.SetRGBA(1, 1, color.RGBA{R: 255, G: 255, B: 255, A: 255})

	require.NoError(t, device.DrawRAW(img))
	require.Len(t, connection.writes, 6)
	assert.Equal(t, []byte{0x07, 0xE0, 0xFF, 0xFF, 0xF8, 0x00, 0x00, 0x1F}, connection.writes[5].data)
}

func TestDrawRAWRGBAPathMatchesGenericPath(t *testing.T) {
	rotations := []Rotation{ROTATION_NONE, ROTATION_90, ROTATION_180, ROTATION_270}
	for _, rotation := range rotations {
		t.Run(rotationName(rotation), func(t *testing.T) {
			cfg := Opts{Width: 2, Height: 3, Rotation: rotation}
			rgbaDevice, rgbaConnection, _ := newTestDevice(t, cfg)
			genericDevice, genericConnection, _ := newTestDevice(t, cfg)
			width, height := rgbaDevice.Size()
			backing := image.NewRGBA(image.Rect(5, 7, 9+int(width), 11+int(height)))
			rect := image.Rect(7, 9, 7+int(width), 9+int(height))
			img := backing.SubImage(rect).(*image.RGBA)
			for y := rect.Min.Y; y < rect.Max.Y; y++ {
				for x := rect.Min.X; x < rect.Max.X; x++ {
					img.SetRGBA(x, y, color.RGBA{R: uint8(x * 17), G: uint8(y * 19), B: uint8((x + y) * 13), A: 127})
				}
			}

			require.NoError(t, rgbaDevice.DrawRAW(img))
			require.NoError(t, genericDevice.DrawRAW(struct{ image.Image }{img}))
			assert.Equal(t, genericConnection.writes, rgbaConnection.writes)
		})
	}
	t.Run("chunked subimage", func(t *testing.T) {
		cfg := Opts{Width: 50, Height: 50, Rotation: ROTATION_270}
		rgbaDevice, rgbaConnection, _ := newTestDevice(t, cfg)
		genericDevice, genericConnection, _ := newTestDevice(t, cfg)
		rgbaConnection.maxTx = 4095
		genericConnection.maxTx = 4095
		backing := image.NewRGBA(image.Rect(5, 7, 59, 61))
		rect := image.Rect(7, 9, 57, 59)
		img := backing.SubImage(rect).(*image.RGBA)
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			for x := rect.Min.X; x < rect.Max.X; x++ {
				img.SetRGBA(x, y, color.RGBA{R: uint8(x * 17), G: uint8(y * 19), B: uint8((x + y) * 13), A: 127})
			}
		}

		require.NoError(t, rgbaDevice.DrawRAW(img))
		require.NoError(t, genericDevice.DrawRAW(struct{ image.Image }{img}))
		assert.Equal(t, genericConnection.writes, rgbaConnection.writes)
	})
}

func TestTransferLimitPreservesPixelAlignment(t *testing.T) {
	paths := []struct {
		name  string
		image func(*image.RGBA) image.Image
	}{
		{name: "RGBA", image: func(img *image.RGBA) image.Image { return img }},
		{name: "generic", image: func(img *image.RGBA) image.Image { return struct{ image.Image }{img} }},
	}
	for _, path := range paths {
		t.Run(path.name, func(t *testing.T) {
			device, connection, _ := newTestDevice(t, Opts{Width: 50, Height: 50})
			connection.maxTx = 4095
			img := image.NewRGBA(image.Rect(0, 0, 50, 50))

			require.NoError(t, device.DrawRAW(path.image(img)))
			require.Len(t, connection.writes, 7)
			assert.Len(t, connection.writes[5].data, 4094)
			assert.Len(t, connection.writes[6].data, 906)
		})
	}
}

func TestDrawRAWPropagatesSPIErrors(t *testing.T) {
	paths := []struct {
		name  string
		image func(*image.RGBA) image.Image
	}{
		{name: "RGBA", image: func(img *image.RGBA) image.Image { return img }},
		{name: "generic", image: func(img *image.RGBA) image.Image { return struct{ image.Image }{img} }},
	}
	for _, path := range paths {
		t.Run(path.name, func(t *testing.T) {
			device, connection, _ := newTestDevice(t, Opts{Width: 50, Height: 50})
			connection.failAt = 6

			err := device.DrawRAW(path.image(image.NewRGBA(image.Rect(0, 0, 50, 50))))
			assert.ErrorContains(t, err, "SPI failure")
		})
	}
}

func TestDrawRAWReusesTransferBuffer(t *testing.T) {
	device, _, _ := newTestDevice(t, Opts{Width: 2, Height: 2})
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	require.NoError(t, device.DrawRAW(img))
	first := &device.transfer[:1][0]

	require.NoError(t, device.DrawRAW(img))
	assert.Same(t, first, &device.transfer[:1][0])
}

func TestOperationsPropagateSPIErrors(t *testing.T) {
	device, connection, _ := newTestDevice(t, Opts{Width: 2, Height: 2})
	connection.failAt = 1

	err := device.FillScreen(color.RGBA{A: 255})
	assert.ErrorContains(t, err, "SPI failure")
}

func TestInitializationPropagatesSPIErrors(t *testing.T) {
	dc := &gpiotest.Pin{N: "dc"}
	connection := &recordingConn{dc: dc, failAt: 1}

	device, err := newST7789Device(connection, dc, Opts{Width: 2, Height: 2}, func(time.Duration) {})
	assert.Nil(t, device)
	assert.ErrorContains(t, err, "SPI failure")
}

func TestDrawRAWRejectsWrongDimensions(t *testing.T) {
	device, _, _ := newTestDevice(t, Opts{Width: 2, Height: 2})

	err := device.DrawRAW(image.NewRGBA(image.Rect(0, 0, 1, 2)))
	assert.ErrorContains(t, err, "image is 1x2, display is 2x2")
}

func BenchmarkDrawRAW(b *testing.B) {
	// Measure steady-state conversion; physical frame rate remains bounded by SPI.
	dc := &gpiotest.Pin{N: "dc"}
	device, err := newST7789Device(discardConn{}, dc, DefaultOpts, func(time.Duration) {})
	require.NoError(b, err)
	img := image.NewRGBA(image.Rect(0, 0, 240, 240))
	require.NoError(b, device.DrawRAW(img))
	b.SetBytes(240 * 240 * 2)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := device.DrawRAW(img); err != nil {
			b.Fatal(err)
		}
	}
}

func TestPowerControlsPanelAndBacklight(t *testing.T) {
	device, connection, backlight := newTestDevice(t, Opts{Width: 2, Height: 2})

	require.NoError(t, device.PowerOff())
	assert.Equal(t, gpio.Low, backlight.Read())
	assert.Equal(t, []byte{DISPOFF, SLPIN}, commandBytes(connection.writes))

	connection.reset()
	require.NoError(t, device.PowerOn())
	assert.Equal(t, gpio.High, backlight.Read())
	assert.Equal(t, []byte{SLPOUT, DISPON}, commandBytes(connection.writes))
}

func TestRGBATo565(t *testing.T) {
	tests := []struct {
		name  string
		color color.RGBA
		want  uint16
	}{
		{name: "black", color: color.RGBA{A: 255}, want: 0x0000},
		{name: "white", color: color.RGBA{R: 255, G: 255, B: 255, A: 255}, want: 0xFFFF},
		{name: "red", color: color.RGBA{R: 255, A: 255}, want: 0xF800},
		{name: "green", color: color.RGBA{G: 255, A: 255}, want: 0x07E0},
		{name: "blue", color: color.RGBA{B: 255, A: 255}, want: 0x001F},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, RGBATo565(test.color))
		})
	}
}

func rotationName(rotation Rotation) string {
	return []string{"none", "90", "180", "270"}[rotation%4]
}

func commandBytes(writes []spiWrite) []byte {
	commands := make([]byte, 0)
	for _, write := range writes {
		if !write.dataMode && len(write.data) == 1 {
			commands = append(commands, write.data[0])
		}
	}
	return commands
}

func assertCommandData(t *testing.T, writes []spiWrite, command byte, want []byte) {
	t.Helper()
	for index, write := range writes {
		if !write.dataMode && len(write.data) == 1 && write.data[0] == command {
			require.Less(t, index+1, len(writes))
			assert.True(t, writes[index+1].dataMode)
			assert.Equal(t, want, writes[index+1].data)
			return
		}
	}
	t.Fatalf("command 0x%02x not found", command)
}
