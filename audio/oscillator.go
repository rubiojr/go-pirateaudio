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
	stream.sineStep, stream.cosineStep = math.Sincos(2 * math.Pi * stream.step)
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
	for i := range samples {
		sample := s.sample()
		samples[i] = [2]float64{sample, sample}
	}
	return len(samples), true
}

func (s *oscillatorStreamer) Err() error { return nil }

func (s *oscillatorStreamer) sample() float64 {
	if s.waveform == WaveSine {
		sample := s.sine
		s.sine, s.cosine = s.sine*s.cosineStep+s.cosine*s.sineStep, s.cosine*s.cosineStep-s.sine*s.sineStep
		return sample
	}
	sample := oscillatorSample(s.waveform, s.phase)
	s.phase += s.step
	if s.phase >= 1 {
		s.phase--
	}
	return sample
}

func oscillatorSample(waveform Waveform, phase float64) float64 {
	switch waveform {
	case WaveSine:
		return math.Sin(2 * math.Pi * phase)
	case WaveSquare:
		if phase < 0.5 {
			return 1
		}
		return -1
	case WaveTriangle:
		if phase < 0.5 {
			return 4*phase - 1
		}
		return 3 - 4*phase
	case WaveSaw:
		return 2*phase - 1
	default:
		return 0
	}
}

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
