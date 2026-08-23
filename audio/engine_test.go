package audio

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubOutput struct {
	mu           sync.Mutex
	players      []*stubPlayer
	suspendCalls int
	err          error
}

func (o *stubOutput) Play(stream beep.Streamer, volume float64) (outputPlayer, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return nil, o.err
	}
	player := &stubPlayer{stream: stream, volume: volume, done: make(chan struct{})}
	o.players = append(o.players, player)
	return player, nil
}

func (o *stubOutput) Suspend() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.suspendCalls++
	return nil
}

func (o *stubOutput) Err() error { return o.err }

type stubPlayer struct {
	mu         sync.Mutex
	stream     beep.Streamer
	volume     float64
	stopCalls  int
	finishOnce sync.Once
	done       chan struct{}
	err        error
}

func (p *stubPlayer) Done() <-chan struct{} { return p.done }

func (p *stubPlayer) Stop() {
	p.mu.Lock()
	p.stopCalls++
	p.mu.Unlock()
	p.finishWithError(nil)
}

func (p *stubPlayer) SetVolume(volume float64) error {
	select {
	case <-p.done:
		return ErrClosed
	default:
	}
	p.mu.Lock()
	p.volume = volume
	p.mu.Unlock()
	return nil
}

func (p *stubPlayer) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

func (p *stubPlayer) finishWithError(err error) {
	p.finishOnce.Do(func() {
		p.mu.Lock()
		p.err = err
		p.mu.Unlock()
		close(p.done)
	})
}

func TestEnginePlaysAndStopsVoice(t *testing.T) {
	output := &stubOutput{}
	engine := testEngine(output)
	voice, err := engine.Play(constant([2]float64{1, 1}))
	require.NoError(t, err)
	require.Len(t, output.players, 1)
	player := output.players[0]

	assert.InDelta(t, 0.2, player.volume, 0.000001)
	require.NoError(t, voice.SetVolume(0.5))
	assert.InDelta(t, 0.1, player.volume, 0.000001)
	require.NoError(t, voice.Stop())
	assert.ErrorIs(t, voice.SetVolume(0.5), ErrClosed)
	assert.Equal(t, 1, player.stopCalls)
	assert.Empty(t, engine.voices)
}

func TestEngineCloseStopsVoicesAndIsIdempotent(t *testing.T) {
	output := &stubOutput{}
	engine := testEngine(output)
	_, err := engine.Play(constant([2]float64{}))
	require.NoError(t, err)

	require.NoError(t, engine.Close())
	require.NoError(t, engine.Close())
	assert.Equal(t, 1, output.suspendCalls)
	assert.Equal(t, 1, output.players[0].stopCalls)
	_, err = engine.Play(constant([2]float64{}))
	assert.ErrorIs(t, err, ErrClosed)
}

func TestVoiceFinishesWhenPlayerStops(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "end of stream"},
		{name: "playback error", err: errors.New("speaker disconnected")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			output := &stubOutput{}
			engine := testEngine(output)
			voice, err := engine.Play(constant([2]float64{}))
			require.NoError(t, err)
			output.players[0].finishWithError(test.err)

			select {
			case <-voice.Done():
			case <-time.After(time.Second):
				t.Fatal("voice did not finish")
			}
			assert.ErrorIs(t, voice.Wait(), test.err)
			assert.Empty(t, engine.voices)
		})
	}
}

func TestEngineRejectsInvalidPlayback(t *testing.T) {
	engine := testEngine(&stubOutput{})
	_, err := engine.Play(nil)
	assert.Error(t, err)

	outputErr := errors.New("output failed")
	engine = testEngine(&stubOutput{err: outputErr})
	_, err = engine.Play(constant([2]float64{}))
	assert.ErrorIs(t, err, outputErr)
}

func TestValidateOptions(t *testing.T) {
	tests := []struct {
		name    string
		options Options
		wantErr bool
	}{
		{name: "defaults", options: DefaultOptions},
		{name: "sample rate", options: Options{SampleRate: 0, MasterVolume: 0.2}, wantErr: true},
		{name: "buffer size", options: Options{SampleRate: 48_000, BufferSize: -time.Millisecond, MasterVolume: 0.2}, wantErr: true},
		{name: "volume", options: Options{SampleRate: 48_000, MasterVolume: 2}, wantErr: true},
		{name: "card selectors", options: Options{SampleRate: 48_000, MasterVolume: 0.2, CardName: "card", Card: 1}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateOptions(test.options)
			if test.wantErr {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func testEngine(output outputContext) *Engine {
	return &Engine{
		output:       output,
		sampleRate:   DefaultSampleRate,
		masterVolume: 0.2,
		voices:       make(map[*Voice]struct{}),
	}
}
