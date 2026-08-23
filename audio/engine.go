// Package audio plays Beep streams through Pirate Audio's ALSA device.
package audio

import (
	"errors"
	"math"
	"sync"
	"time"

	"github.com/gopxl/beep/v2"
)

const DefaultSampleRate beep.SampleRate = 48_000

// ErrClosed is returned when playback is requested from a closed engine or
// voice.
var ErrClosed = errors.New("audio is closed")

// Options configures an Engine.
type Options struct {
	SampleRate   beep.SampleRate
	BufferSize   time.Duration
	MasterVolume float64
	CardName     string
	Card         uint
	Device       uint
}

// DefaultOptions favors moderate CPU use and a conservative headphone volume.
var DefaultOptions = Options{
	SampleRate:   DefaultSampleRate,
	MasterVolume: 0.20,
	CardName:     "sndrpihifiberry",
}

// Engine owns the process-wide audio output and its active voices. The ALSA
// hardware device is exclusive, so an application must create one Engine.
type Engine struct {
	output       outputContext
	sampleRate   beep.SampleRate
	masterVolume float64

	mu       sync.Mutex
	voices   map[*Voice]struct{}
	closed   bool
	close    sync.Once
	closeErr error
}

// New opens an Engine using DefaultOptions.
func New() (*Engine, error) {
	return Open(DefaultOptions)
}

// Open opens the configured ALSA hardware output.
func Open(options Options) (*Engine, error) {
	if err := validateOptions(options); err != nil {
		return nil, err
	}
	output, err := openOutput(options)
	if err != nil {
		return nil, err
	}
	return &Engine{
		output:       output,
		sampleRate:   options.SampleRate,
		masterVolume: options.MasterVolume,
		voices:       make(map[*Voice]struct{}),
	}, nil
}

func validateOptions(options Options) error {
	if options.SampleRate <= 0 {
		return errors.New("audio sample rate must be positive")
	}
	if uint64(options.SampleRate) > math.MaxUint32 {
		return errors.New("audio sample rate is too large")
	}
	if options.BufferSize < 0 {
		return errors.New("audio buffer size must not be negative")
	}
	if options.MasterVolume < 0 || options.MasterVolume > 1 || math.IsNaN(options.MasterVolume) {
		return errors.New("audio master volume must be between 0 and 1")
	}
	if options.CardName != "" && options.Card != 0 {
		return errors.New("audio card number requires an empty card name")
	}
	return nil
}

// SampleRate returns the rate expected by streams passed to Play.
func (e *Engine) SampleRate() beep.SampleRate {
	if e == nil {
		return 0
	}
	return e.sampleRate
}

// Play starts stream asynchronously and returns a handle for controlling it.
// A Streamer is stateful and must not be passed to Play more than once.
func (e *Engine) Play(stream beep.Streamer) (*Voice, error) {
	if e == nil {
		return nil, ErrClosed
	}
	if stream == nil {
		return nil, errors.New("audio stream is nil")
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, ErrClosed
	}
	player, err := e.output.Play(stream, e.masterVolume)
	if err != nil {
		return nil, err
	}
	voice := &Voice{
		engine:       e,
		player:       player,
		masterVolume: e.masterVolume,
		done:         make(chan struct{}),
	}
	e.voices[voice] = struct{}{}
	go voice.monitor()
	return voice, nil
}

// Close stops all voices and closes the audio output.
func (e *Engine) Close() error {
	if e == nil {
		return nil
	}
	e.close.Do(func() {
		e.mu.Lock()
		e.closed = true
		voices := make([]*Voice, 0, len(e.voices))
		for voice := range e.voices {
			voices = append(voices, voice)
		}
		e.mu.Unlock()

		errs := make([]error, 0, len(voices)+1)
		for _, voice := range voices {
			voice.player.Stop()
		}
		for _, voice := range voices {
			errs = append(errs, voice.Wait())
		}
		errs = append(errs, e.output.Suspend())
		e.closeErr = errors.Join(errs...)
	})
	return e.closeErr
}

func (e *Engine) remove(voice *Voice) {
	e.mu.Lock()
	delete(e.voices, voice)
	e.mu.Unlock()
}

// Voice is one active playback stream.
type Voice struct {
	engine       *Engine
	player       outputPlayer
	masterVolume float64
	done         chan struct{}

	mu        sync.Mutex
	finishErr error
}

// Done is closed after playback finishes or Stop is called.
func (v *Voice) Done() <-chan struct{} {
	return v.done
}

// Wait blocks until playback finishes and returns any playback error.
func (v *Voice) Wait() error {
	<-v.done
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.finishErr
}

// SetVolume sets this voice's volume in the range [0, 1], before the engine's
// master volume is applied.
func (v *Voice) SetVolume(volume float64) error {
	if volume < 0 || volume > 1 || math.IsNaN(volume) {
		return errors.New("audio voice volume must be between 0 and 1")
	}
	select {
	case <-v.done:
		return ErrClosed
	default:
		return v.player.SetVolume(v.masterVolume * volume)
	}
}

// Stop fades out playback. It is safe to call more than once.
func (v *Voice) Stop() error {
	if v == nil {
		return nil
	}
	v.player.Stop()
	return v.Wait()
}

func (v *Voice) monitor() {
	<-v.player.Done()
	v.mu.Lock()
	v.finishErr = v.player.Err()
	v.mu.Unlock()
	v.engine.remove(v)
	close(v.done)
}
