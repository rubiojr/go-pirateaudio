package buttons

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/warthog618/go-gpiocdev"
)

const defaultDebounce = 100 * time.Millisecond

type lineCloser interface {
	Close() error
}

type config struct {
	chip     string
	debounce time.Duration
}

// Option configures a button registration.
type Option func(*config)

// WithChip uses chip and BCM GPIO offsets instead of locating lines by name.
func WithChip(chip string) Option {
	return func(config *config) {
		config.chip = chip
	}
}

// WithDebounce sets the hardware debounce period. A zero period disables it.
func WithDebounce(period time.Duration) Option {
	return func(config *config) {
		config.debounce = period
	}
}

// Button is an active button event registration.
type Button struct {
	line     lineCloser
	close    sync.Once
	closeErr error
}

// Close stops delivering events and releases the GPIO line.
func (b *Button) Close() error {
	if b == nil {
		return nil
	}
	b.close.Do(func() {
		if b.line != nil {
			b.closeErr = b.line.Close()
		}
	})
	return b.closeErr
}

// OnButtonAPressed registers fn for A button presses.
// The callback runs on the GPIO event goroutine and should return promptly.
func OnButtonAPressed(fn func(), options ...Option) (*Button, error) {
	return onButtonPressed(5, fn, options...)
}

// OnButtonBPressed registers fn for B button presses.
// The callback runs on the GPIO event goroutine and should return promptly.
func OnButtonBPressed(fn func(), options ...Option) (*Button, error) {
	return onButtonPressed(6, fn, options...)
}

// OnButtonXPressed registers fn for X button presses.
// The callback runs on the GPIO event goroutine and should return promptly.
func OnButtonXPressed(fn func(), options ...Option) (*Button, error) {
	return onButtonPressed(16, fn, options...)
}

// OnButtonYPressed registers fn for Y button presses.
// The callback runs on the GPIO event goroutine and should return promptly.
func OnButtonYPressed(fn func(), options ...Option) (*Button, error) {
	return onButtonPressed(24, fn, options...)
}

var (
	findLine    = gpiocdev.FindLine
	requestLine = requestGPIOLine
)

func onButtonPressed(n int, fn func(), options ...Option) (*Button, error) {
	if fn == nil {
		return nil, errors.New("button handler is nil")
	}

	cfg := config{debounce: defaultDebounce}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}
	if cfg.debounce < 0 {
		return nil, errors.New("button debounce period must not be negative")
	}

	chip := cfg.chip
	offset := n
	if chip == "" {
		var err error
		chip, offset, err = findLine(fmt.Sprintf("GPIO%d", n))
		if err != nil {
			return nil, fmt.Errorf("find GPIO%d: %w (use WithChip if GPIO lines are unnamed)", n, err)
		}
	}

	line, err := requestLine(chip, offset, cfg.debounce, fn)
	if err != nil && cfg.debounce > 0 && debounceUnsupported(err) {
		line, err = requestLine(chip, offset, 0, fn)
	}
	if err != nil {
		return nil, fmt.Errorf("request GPIO%d on %s: %w", n, chip, err)
	}
	return &Button{line: line}, nil
}

func requestGPIOLine(chip string, offset int, debounce time.Duration, fn func()) (lineCloser, error) {
	options := []gpiocdev.LineReqOption{
		gpiocdev.WithPullUp,
		gpiocdev.WithFallingEdge,
		gpiocdev.WithEventHandler(func(gpiocdev.LineEvent) {
			fn()
		}),
	}
	if debounce > 0 {
		options = append(options, gpiocdev.WithDebounce(debounce))
	}
	return gpiocdev.RequestLine(chip, offset, options...)
}

func debounceUnsupported(err error) bool {
	var incompatibility gpiocdev.ErrUapiIncompatibility
	return errors.As(err, &incompatibility)
}
