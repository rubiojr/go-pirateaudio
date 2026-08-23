package buttons

import (
	"errors"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/warthog618/go-gpiocdev"
)

type testLine struct {
	closed     bool
	closeCalls int
}

func (l *testLine) Close() error {
	l.closed = true
	l.closeCalls++
	return nil
}

func stubGPIO(t *testing.T) {
	t.Helper()
	originalFindLine := findLine
	originalRequestLine := requestLine
	t.Cleanup(func() {
		findLine = originalFindLine
		requestLine = originalRequestLine
	})
}

func TestOnButtonPressedAutoDetectsLine(t *testing.T) {
	stubGPIO(t)

	findLine = func(name string) (string, int, error) {
		assert.Equal(t, "GPIO5", name)
		return "gpiochip4", 12, nil
	}
	line := &testLine{}
	called := false
	requestLine = func(chip string, offset int, debounce time.Duration, fn func()) (lineCloser, error) {
		assert.Equal(t, "gpiochip4", chip)
		assert.Equal(t, 12, offset)
		assert.Equal(t, defaultDebounce, debounce)
		fn()
		return line, nil
	}

	button, err := OnButtonAPressed(func() { called = true })
	require.NoError(t, err)
	assert.True(t, called)
	require.NoError(t, button.Close())
	assert.True(t, line.closed)
}

func TestOnButtonPressedFallsBackWithoutDebounce(t *testing.T) {
	stubGPIO(t)

	findLine = func(string) (string, int, error) {
		return "gpiochip0", 5, nil
	}
	var periods []time.Duration
	requestLine = func(_ string, _ int, period time.Duration, _ func()) (lineCloser, error) {
		periods = append(periods, period)
		if period > 0 {
			return nil, gpiocdev.ErrUapiIncompatibility{Feature: "debounce", AbiVersion: 1}
		}
		return &testLine{}, nil
	}

	button, err := OnButtonAPressed(func() {})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, button.Close()) })
	assert.Equal(t, []time.Duration{defaultDebounce, 0}, periods)
}

func TestOnButtonPressedUsesOptions(t *testing.T) {
	stubGPIO(t)

	findLine = func(string) (string, int, error) {
		return "", 0, errors.New("findLine should not be called")
	}
	requestLine = func(chip string, offset int, debounce time.Duration, _ func()) (lineCloser, error) {
		assert.Equal(t, "/dev/gpiochip9", chip)
		assert.Equal(t, 24, offset)
		assert.Zero(t, debounce)
		return &testLine{}, nil
	}

	button, err := OnButtonYPressed(func() {}, WithChip("/dev/gpiochip9"), WithDebounce(0))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, button.Close()) })
}

func TestOnButtonPressedReturnsErrors(t *testing.T) {
	stubGPIO(t)

	findLine = func(string) (string, int, error) {
		return "gpiochip0", 5, nil
	}
	calls := 0
	requestLine = func(string, int, time.Duration, func()) (lineCloser, error) {
		calls++
		return nil, syscall.EINVAL
	}

	button, err := OnButtonAPressed(func() {})
	assert.Nil(t, button)
	assert.ErrorContains(t, err, "request GPIO5 on gpiochip0")
	assert.Equal(t, 1, calls)
}

func TestButtonCloseIsIdempotent(t *testing.T) {
	line := &testLine{}
	button := &Button{line: line}

	require.NoError(t, button.Close())
	require.NoError(t, button.Close())
	assert.True(t, line.closed)
	assert.Equal(t, 1, line.closeCalls)
}

func TestOnButtonPressedRejectsInvalidArguments(t *testing.T) {
	button, err := OnButtonAPressed(nil)
	assert.Nil(t, button)
	assert.ErrorContains(t, err, "handler is nil")

	button, err = OnButtonAPressed(func() {}, WithDebounce(-time.Millisecond))
	assert.Nil(t, button)
	assert.ErrorContains(t, err, "must not be negative")
}
