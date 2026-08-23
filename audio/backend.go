package audio

import (
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"syscall"
	"time"

	"github.com/gen2brain/alsa"
	"github.com/gopxl/beep/v2"
)

const (
	outputChannels     = 2
	defaultPeriodSize  = 512
	defaultPeriodCount = 4
	minimumPeriodSize  = 128
	maxTransientWrites = 8
	pcmWaitTimeoutMS   = 100
)

type outputContext interface {
	Play(beep.Streamer, float64) (outputPlayer, error)
	Suspend() error
	Err() error
}

type outputPlayer interface {
	Done() <-chan struct{}
	Stop()
	SetVolume(float64) error
	Err() error
}

type pcmDevice interface {
	Write(any) (int, error)
	Stop() error
	Prepare() error
	Close() error
	PeriodSize() uint32
	Wait(int) (bool, error)
}

type alsaOutput struct {
	pcm        pcmDevice
	periodSize int

	mu       sync.Mutex
	err      error
	closed   bool
	stop     chan struct{}
	done     chan struct{}
	close    sync.Once
	closeErr error

	mixMu   sync.Mutex
	mixer   reusableMixer
	players map[*mixerPlayer]struct{}
}

func openOutput(options Options) (outputContext, error) {
	config, err := outputConfig(options)
	if err != nil {
		return nil, err
	}
	card, err := outputCard(options)
	if err != nil {
		return nil, err
	}
	pcm, err := alsa.PcmOpen(card, options.Device, alsa.PCM_OUT|alsa.PCM_NONBLOCK|alsa.PCM_NORESTART, &config)
	if err != nil {
		return nil, fmt.Errorf("open ALSA hw:%d,%d: %w", card, options.Device, err)
	}
	actual := pcm.Config()
	if actual.Rate != config.Rate || actual.Channels != config.Channels {
		_ = pcm.Close()
		return nil, fmt.Errorf("ALSA hw:%d,%d negotiated unsupported parameters: rate=%d channels=%d", card, options.Device, actual.Rate, actual.Channels)
	}
	return newALSAOutput(pcm), nil
}

func outputConfig(options Options) (alsa.Config, error) {
	periodSize, err := outputPeriodSize(options)
	if err != nil {
		return alsa.Config{}, err
	}
	bufferSize := periodSize * defaultPeriodCount
	silenceSize := bufferSize - periodSize
	return alsa.Config{
		Channels:         outputChannels,
		Rate:             uint32(options.SampleRate),
		PeriodSize:       periodSize,
		PeriodCount:      defaultPeriodCount,
		Format:           alsa.SNDRV_PCM_FORMAT_S32_LE,
		StartThreshold:   periodSize,
		StopThreshold:    bufferSize,
		SilenceThreshold: silenceSize,
		SilenceSize:      silenceSize,
		AvailMin:         periodSize,
	}, nil
}

func outputPeriodSize(options Options) (uint32, error) {
	if options.BufferSize == 0 {
		return defaultPeriodSize, nil
	}
	bufferFrames, err := durationInFrames(options.BufferSize, options.SampleRate)
	if err != nil {
		return 0, err
	}
	periodSize := bufferFrames / defaultPeriodCount
	if periodSize < minimumPeriodSize {
		return 0, fmt.Errorf("audio buffer size must be at least %s", minimumBufferSize(options.SampleRate))
	}
	if periodSize > math.MaxUint32/defaultPeriodCount {
		return 0, errors.New("audio buffer size is too large")
	}
	return uint32(periodSize), nil
}

func minimumBufferSize(sampleRate beep.SampleRate) time.Duration {
	nanoseconds := int64(time.Second) * minimumPeriodSize * defaultPeriodCount
	return time.Duration((nanoseconds + int64(sampleRate) - 1) / int64(sampleRate))
}

func outputCard(options Options) (uint, error) {
	if options.CardName == "" {
		return options.Card, nil
	}
	cards, err := alsa.EnumerateCards()
	if err != nil {
		return 0, fmt.Errorf("find ALSA card %q: %w", options.CardName, err)
	}
	for _, card := range cards {
		if card.Name == options.CardName {
			return uint(card.ID), nil
		}
	}
	return 0, fmt.Errorf("ALSA card %q not found", options.CardName)
}

func newALSAOutput(pcm pcmDevice) *alsaOutput {
	output := &alsaOutput{
		pcm:        pcm,
		periodSize: int(pcm.PeriodSize()),
		players:    make(map[*mixerPlayer]struct{}),
		stop:       make(chan struct{}),
		done:       make(chan struct{}),
	}
	go output.render()
	return output
}

func (o *alsaOutput) Play(source beep.Streamer, volume float64) (outputPlayer, error) {
	if source == nil {
		return nil, errors.New("audio source is nil")
	}
	player := &mixerPlayer{
		output:        o,
		source:        source,
		volume:        volume,
		currentVolume: volume,
		done:          make(chan struct{}),
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return nil, ErrClosed
	}
	if o.err != nil {
		return nil, fmt.Errorf("audio output: %w", o.err)
	}
	o.mixMu.Lock()
	o.players[player] = struct{}{}
	o.mixer.Add(player)
	o.mixMu.Unlock()
	return player, nil
}

func (o *alsaOutput) Suspend() error {
	o.close.Do(func() {
		o.mu.Lock()
		o.closed = true
		o.mu.Unlock()
		close(o.stop)
		<-o.done
		o.closeErr = errors.Join(o.pcm.Stop(), o.pcm.Close())
	})
	return o.closeErr
}

func (o *alsaOutput) Err() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.err
}

func (o *alsaOutput) render() {
	defer func() {
		o.mixMu.Lock()
		o.finishPlayers(ErrClosed)
		o.mixMu.Unlock()
		close(o.done)
	}()
	samples := make([][2]float64, o.periodSize)
	output := make([]int32, o.periodSize*outputChannels)
	for {
		select {
		case <-o.stop:
			return
		default:
		}

		o.mixMu.Lock()
		active := o.mixer.Len() > 0
		if active {
			o.mixer.Stream(samples)
		}
		o.mixMu.Unlock()
		if active {
			for i, sample := range samples {
				output[i*outputChannels] = sampleToInt32(sample[0])
				output[i*outputChannels+1] = sampleToInt32(sample[1])
			}
		} else {
			clear(output)
		}
		if _, err := writePeriod(o.pcm, output); err != nil {
			o.fail(fmt.Errorf("write ALSA audio: %w", err))
			return
		}
		o.mixMu.Lock()
		o.completeMixedPlayers()
		o.mixMu.Unlock()
	}
}

func (o *alsaOutput) fail(err error) {
	o.mu.Lock()
	if o.err == nil {
		o.err = err
	}
	o.mixMu.Lock()
	o.finishPlayers(err)
	o.mixMu.Unlock()
	o.mu.Unlock()
}

func (o *alsaOutput) finishPlayers(err error) {
	for player := range o.players {
		player.complete(err)
	}
	o.mixer.Clear()
}

func (o *alsaOutput) completeMixedPlayers() {
	for player := range o.players {
		if player.finishing {
			player.complete(nil)
		}
	}
}

type mixerPlayer struct {
	output *alsaOutput
	source beep.Streamer
	done   chan struct{}

	volume        float64
	currentVolume float64
	stopping      bool
	finishing     bool
	finished      bool
	err           error
}

func (p *mixerPlayer) Stream(samples [][2]float64) (int, bool) {
	if p.finished || p.finishing {
		return 0, false
	}
	n, ok := p.source.Stream(samples)
	if n < 0 || n > len(samples) {
		p.markFinished(fmt.Errorf("audio source returned invalid sample count %d", n))
		return 0, false
	}
	if n == 0 && ok {
		p.markFinished(io.ErrNoProgress)
		return 0, false
	}

	targetVolume := p.volume
	if targetVolume == p.currentVolume {
		if targetVolume != 1 {
			for i := range samples[:n] {
				samples[i][0] *= targetVolume
				samples[i][1] *= targetVolume
			}
		}
	} else {
		step := 0.0
		if n > 0 {
			step = (targetVolume - p.currentVolume) / float64(n)
		}
		volume := p.currentVolume
		for i := range samples[:n] {
			volume += step
			samples[i][0] *= volume
			samples[i][1] *= volume
		}
	}
	p.currentVolume = targetVolume

	if p.stopping || n < len(samples) || !ok {
		p.markFinished(nil)
		return n, n > 0
	}
	return n, true
}

func (p *mixerPlayer) Err() error {
	p.output.mixMu.Lock()
	defer p.output.mixMu.Unlock()
	return p.err
}

func (p *mixerPlayer) Done() <-chan struct{} {
	return p.done
}

func (p *mixerPlayer) Stop() {
	p.output.mixMu.Lock()
	if !p.finished && !p.finishing {
		p.stopping = true
		p.volume = 0
	}
	p.output.mixMu.Unlock()
}

func (p *mixerPlayer) SetVolume(volume float64) error {
	p.output.mixMu.Lock()
	defer p.output.mixMu.Unlock()
	if p.finished || p.finishing || p.stopping {
		return ErrClosed
	}
	p.volume = max(0, min(1, volume))
	return nil
}

func (p *mixerPlayer) markFinished(err error) {
	if p.finished || p.finishing {
		return
	}
	p.finishing = true
	p.err = errors.Join(p.source.Err(), err)
}

func (p *mixerPlayer) complete(err error) {
	if p.finished {
		return
	}
	p.finished = true
	p.stopping = false
	p.finishing = false
	p.err = errors.Join(p.err, p.source.Err(), err)
	delete(p.output.players, p)
	close(p.done)
}

func sampleToInt32(sample float64) int32 {
	if math.IsNaN(sample) {
		return 0
	}
	if sample <= -1 {
		return math.MinInt32
	}
	if sample >= 1 {
		return math.MaxInt32
	}
	return int32(sample * math.MaxInt32)
}

func writePeriod(pcm pcmDevice, samples []int32) (int, error) {
	written := 0
	transientWrites := 0
	for written < len(samples)/outputChannels {
		n, err := pcm.Write(samples[written*outputChannels:])
		remaining := len(samples)/outputChannels - written
		if n < 0 || n > remaining {
			return written, fmt.Errorf("ALSA returned invalid frame count %d", n)
		}
		written += n
		if n > 0 {
			transientWrites = 0
		}
		if err == nil {
			if n == 0 {
				return written, io.ErrNoProgress
			}
			continue
		}
		retry, retryErr := retryPCMWrite(pcm, err)
		if !retry || retryErr != nil {
			return written, retryErr
		}
		transientWrites++
		if transientWrites >= maxTransientWrites {
			return written, io.ErrNoProgress
		}
	}
	return written, nil
}

func retryPCMWrite(pcm pcmDevice, writeErr error) (bool, error) {
	if errors.Is(writeErr, syscall.EINTR) {
		return true, nil
	}
	if errors.Is(writeErr, syscall.EPIPE) || errors.Is(writeErr, syscall.ESTRPIPE) {
		return true, preparePCM(pcm)
	}
	if !errors.Is(writeErr, syscall.EAGAIN) {
		return false, writeErr
	}
	_, waitErr := pcm.Wait(pcmWaitTimeoutMS)
	if waitErr == nil {
		return true, nil
	}
	if errors.Is(waitErr, syscall.EPIPE) || errors.Is(waitErr, syscall.ESTRPIPE) {
		return true, preparePCM(pcm)
	}
	return false, fmt.Errorf("wait for ALSA audio: %w", waitErr)
}

func preparePCM(pcm pcmDevice) error {
	if err := pcm.Prepare(); err != nil {
		return fmt.Errorf("recover ALSA audio: %w", err)
	}
	return nil
}

var _ beep.Streamer = (*mixerPlayer)(nil)
