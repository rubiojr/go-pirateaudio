package audio

import (
	"errors"
	"io"
	"math"
	"time"

	"github.com/gopxl/beep/v2"
)

// ADSR describes an attack, decay, sustain and release amplitude envelope.
// Sustain is a normalized level in the range [0, 1].
type ADSR struct {
	Attack  time.Duration
	Decay   time.Duration
	Sustain float64
	Release time.Duration
}

// Envelope applies envelope to source. Gate is the time before release starts;
// the resulting stream lasts for gate plus envelope.Release.
func Envelope(source beep.Streamer, sampleRate beep.SampleRate, gate time.Duration, envelope ADSR) (beep.Streamer, error) {
	if source == nil {
		return nil, errors.New("audio source is nil")
	}
	if gate < 0 || envelope.Attack < 0 || envelope.Decay < 0 || envelope.Release < 0 {
		return nil, errors.New("audio envelope durations must not be negative")
	}
	if envelope.Sustain < 0 || envelope.Sustain > 1 || math.IsNaN(envelope.Sustain) {
		return nil, errors.New("audio envelope sustain must be between 0 and 1")
	}
	gateFrames, err := durationInFrames(gate, sampleRate)
	if err != nil {
		return nil, err
	}
	attackFrames, err := durationInFrames(envelope.Attack, sampleRate)
	if err != nil {
		return nil, err
	}
	decayFrames, err := durationInFrames(envelope.Decay, sampleRate)
	if err != nil {
		return nil, err
	}
	releaseFrames, err := durationInFrames(envelope.Release, sampleRate)
	if err != nil {
		return nil, err
	}
	if gateFrames > math.MaxInt-releaseFrames {
		return nil, errors.New("audio envelope duration is too large")
	}
	stream := &envelopeStreamer{
		source:        source,
		gateFrames:    gateFrames,
		attackFrames:  attackFrames,
		decayFrames:   decayFrames,
		releaseFrames: releaseFrames,
		sustain:       envelope.Sustain,
		remaining:     gateFrames + releaseFrames,
	}
	if attackFrames > 0 {
		stream.attackSlope = 1 / float64(attackFrames)
	}
	if decayFrames > 0 {
		stream.decaySlope = (1 - stream.sustain) / float64(decayFrames)
	}
	stream.releaseStart = stream.heldLevel(gateFrames)
	if releaseFrames > 0 {
		stream.releaseSlope = stream.releaseStart / float64(releaseFrames)
	}
	return stream, nil
}

type envelopeStreamer struct {
	source        beep.Streamer
	position      int
	remaining     int
	gateFrames    int
	attackFrames  int
	decayFrames   int
	releaseFrames int
	sustain       float64
	attackSlope   float64
	decaySlope    float64
	releaseStart  float64
	releaseSlope  float64
	err           error
	done          bool
}

func (s *envelopeStreamer) Stream(samples [][2]float64) (int, bool) {
	if s.done || s.remaining == 0 || s.err != nil {
		return 0, false
	}
	if len(samples) > s.remaining {
		samples = samples[:s.remaining]
	}
	n, ok := s.source.Stream(samples)
	if n < 0 || n > len(samples) {
		s.err = errors.New("audio source returned an invalid sample count")
		return 0, false
	}
	if n == 0 && ok {
		s.err = io.ErrNoProgress
		return 0, false
	}
	for i := range samples[:n] {
		level := s.level(s.position + i)
		samples[i][0] *= level
		samples[i][1] *= level
	}
	s.position += n
	s.remaining -= n
	if n < len(samples) || !ok || s.remaining == 0 {
		s.done = true
		return n, n > 0
	}
	return n, true
}

func (s *envelopeStreamer) Err() error {
	return errors.Join(s.err, s.source.Err())
}

func (s *envelopeStreamer) level(position int) float64 {
	if position < s.gateFrames {
		return s.heldLevel(position)
	}
	if s.releaseFrames == 0 {
		return 0
	}
	releasePosition := position - s.gateFrames
	// Stream caps position before releasePosition reaches releaseFrames.
	return s.releaseStart - float64(releasePosition)*s.releaseSlope
}

func (s *envelopeStreamer) heldLevel(position int) float64 {
	if position < s.attackFrames {
		return float64(position) * s.attackSlope
	}
	position -= s.attackFrames
	if position < s.decayFrames {
		return 1 - float64(position)*s.decaySlope
	}
	return s.sustain
}

func durationInFrames(duration time.Duration, sampleRate beep.SampleRate) (int, error) {
	if duration < 0 {
		return 0, errors.New("audio duration must not be negative")
	}
	if sampleRate <= 0 {
		return 0, errors.New("audio sample rate must be positive")
	}
	if uint64(sampleRate) > math.MaxUint32 {
		return 0, errors.New("audio sample rate is too large")
	}
	seconds := duration / time.Second
	remainder := duration % time.Second
	if seconds > time.Duration(math.MaxInt)/time.Duration(sampleRate) {
		return 0, errors.New("audio duration is too large")
	}
	frames := int(seconds) * int(sampleRate)
	extra := int(int64(remainder) * int64(sampleRate) / int64(time.Second))
	if frames > math.MaxInt-extra {
		return 0, errors.New("audio duration is too large")
	}
	return frames + extra, nil
}

var _ beep.Streamer = (*envelopeStreamer)(nil)
