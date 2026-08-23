package audio

import (
	"errors"
	"math"
	"math/rand"

	"github.com/gopxl/beep/v2"
)

// Waveform identifies an oscillator shape.
type Waveform uint8

const (
	WaveSine Waveform = iota
	WaveSquare
	WaveTriangle
	WaveSaw
)

// Oscillator returns an infinite oscillator at frequency Hz.
func Oscillator(sampleRate beep.SampleRate, waveform Waveform, frequency float64) (beep.Streamer, error) {
	if sampleRate <= 0 {
		return nil, errors.New("audio sample rate must be positive")
	}
	if frequency < 0 || math.IsNaN(frequency) || math.IsInf(frequency, 0) {
		return nil, errors.New("audio oscillator frequency must be finite and non-negative")
	}
	if frequency >= float64(sampleRate)/2 {
		return nil, errors.New("audio oscillator frequency must be below the Nyquist limit")
	}
	if waveform > WaveSaw {
		return nil, errors.New("unknown audio waveform")
	}
	stream := &oscillatorStreamer{
		waveform: waveform,
		step:     frequency / float64(sampleRate),
		cosine:   1,
	}
	if waveform == WaveSine {
		stream.sineStep, stream.cosineStep = math.Sincos(2 * math.Pi * stream.step)
	}
	return stream, nil
}

func Sine(sampleRate beep.SampleRate, frequency float64) (beep.Streamer, error) {
	return Oscillator(sampleRate, WaveSine, frequency)
}

func Square(sampleRate beep.SampleRate, frequency float64) (beep.Streamer, error) {
	return Oscillator(sampleRate, WaveSquare, frequency)
}

func Triangle(sampleRate beep.SampleRate, frequency float64) (beep.Streamer, error) {
	return Oscillator(sampleRate, WaveTriangle, frequency)
}

func Saw(sampleRate beep.SampleRate, frequency float64) (beep.Streamer, error) {
	return Oscillator(sampleRate, WaveSaw, frequency)
}

type oscillatorStreamer struct {
	waveform   Waveform
	phase      float64
	step       float64
	sine       float64
	cosine     float64
	sineStep   float64
	cosineStep float64
}

func (s *oscillatorStreamer) Stream(samples [][2]float64) (int, bool) {
	switch s.waveform {
	case WaveSine:
		s.streamSine(samples)
	case WaveSquare:
		s.streamSquare(samples)
	case WaveTriangle:
		s.streamTriangle(samples)
	case WaveSaw:
		s.streamSaw(samples)
	default:
		clear(samples)
	}
	return len(samples), true
}

func (s *oscillatorStreamer) streamSine(samples [][2]float64) {
	sine, cosine := s.sine, s.cosine
	for i := range samples {
		samples[i] = [2]float64{sine, sine}
		sine, cosine = sine*s.cosineStep+cosine*s.sineStep, cosine*s.cosineStep-sine*s.sineStep
	}
	s.sine, s.cosine = sine, cosine
}

func (s *oscillatorStreamer) streamSquare(samples [][2]float64) {
	phase := s.phase
	for i := range samples {
		sample := -1.0
		if phase < 0.5 {
			sample = 1
		}
		samples[i] = [2]float64{sample, sample}
		phase += s.step
		// Oscillator validation keeps step below 0.5, so one wrap is enough.
		if phase >= 1 {
			phase--
		}
	}
	s.phase = phase
}

func (s *oscillatorStreamer) streamTriangle(samples [][2]float64) {
	phase := s.phase
	for i := range samples {
		sample := 3 - 4*phase
		if phase < 0.5 {
			sample = 4*phase - 1
		}
		samples[i] = [2]float64{sample, sample}
		phase += s.step
		// Oscillator validation keeps step below 0.5, so one wrap is enough.
		if phase >= 1 {
			phase--
		}
	}
	s.phase = phase
}

func (s *oscillatorStreamer) streamSaw(samples [][2]float64) {
	phase := s.phase
	for i := range samples {
		sample := 2*phase - 1
		samples[i] = [2]float64{sample, sample}
		phase += s.step
		// Oscillator validation keeps step below 0.5, so one wrap is enough.
		if phase >= 1 {
			phase--
		}
	}
	s.phase = phase
}

func (s *oscillatorStreamer) Err() error { return nil }

// Noise returns an infinite deterministic stereo white-noise stream.
func Noise(seed int64) beep.Streamer {
	return &noiseStreamer{random: rand.New(rand.NewSource(seed))}
}

type noiseStreamer struct {
	random *rand.Rand
}

func (s *noiseStreamer) Stream(samples [][2]float64) (int, bool) {
	for i := range samples {
		sample := s.random.Float64()*2 - 1
		samples[i] = [2]float64{sample, sample}
	}
	return len(samples), true
}

func (s *noiseStreamer) Err() error { return nil }

var (
	_ beep.Streamer = (*oscillatorStreamer)(nil)
	_ beep.Streamer = (*noiseStreamer)(nil)
)
