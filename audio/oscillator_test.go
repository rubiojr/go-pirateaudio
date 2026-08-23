package audio

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSineWave(t *testing.T) {
	stream, err := Sine(8, 1)
	require.NoError(t, err)
	samples := make([][2]float64, 8)
	n, ok := stream.Stream(samples)
	require.True(t, ok)
	require.Equal(t, len(samples), n)

	expected := []float64{0, 0.70710678, 1, 0.70710678, 0, -0.70710678, -1, -0.70710678}
	for i, sample := range samples {
		assert.InDelta(t, expected[i], sample[0], 0.000001)
		assert.Equal(t, sample[0], sample[1])
	}
}

func TestBasicWaveforms(t *testing.T) {
	tests := []struct {
		name     string
		waveform Waveform
		expected []float64
	}{
		{name: "square", waveform: WaveSquare, expected: []float64{1, 1, 1, 1, -1, -1, -1, -1}},
		{name: "triangle", waveform: WaveTriangle, expected: []float64{-1, -0.5, 0, 0.5, 1, 0.5, 0, -0.5}},
		{name: "saw", waveform: WaveSaw, expected: []float64{-1, -0.75, -0.5, -0.25, 0, 0.25, 0.5, 0.75}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stream, err := Oscillator(8, test.waveform, 1)
			require.NoError(t, err)
			samples := make([][2]float64, len(test.expected))
			stream.Stream(samples)
			for index, expected := range test.expected {
				assert.Equal(t, [2]float64{expected, expected}, samples[index])
			}
		})
	}
}

func TestOscillatorsCreateIndependentStreams(t *testing.T) {
	first, err := Saw(8, 2)
	require.NoError(t, err)
	second, err := Saw(8, 2)
	require.NoError(t, err)

	firstSamples := make([][2]float64, 3)
	secondSamples := make([][2]float64, 3)
	first.Stream(firstSamples)
	second.Stream(secondSamples)
	assert.Equal(t, firstSamples, secondSamples)
}

func TestOscillatorsPreservePhaseAcrossBuffers(t *testing.T) {
	for waveform := WaveSine; waveform <= WaveSaw; waveform++ {
		t.Run(waveformName(waveform), func(t *testing.T) {
			continuous, err := Oscillator(48_000, waveform, 440)
			require.NoError(t, err)
			want := make([][2]float64, 17)
			continuous.Stream(want)

			chunked, err := Oscillator(48_000, waveform, 440)
			require.NoError(t, err)
			got := make([][2]float64, 17)
			chunked.Stream(got[:3])
			chunked.Stream(got[3:8])
			chunked.Stream(got[8:])
			assert.Equal(t, want, got)
		})
	}
}

func TestOscillatorInvalidInternalWaveformWritesSilence(t *testing.T) {
	stream := &oscillatorStreamer{waveform: Waveform(99)}
	samples := [][2]float64{{1, 1}}
	n, ok := stream.Stream(samples)
	assert.Equal(t, 1, n)
	assert.True(t, ok)
	assert.Equal(t, [2]float64{}, samples[0])
}

func TestNoiseIsDeterministic(t *testing.T) {
	first := make([][2]float64, 16)
	second := make([][2]float64, 16)
	Noise(42).Stream(first)
	Noise(42).Stream(second)
	assert.Equal(t, first, second)
	for _, sample := range first {
		assert.GreaterOrEqual(t, sample[0], -1.0)
		assert.LessOrEqual(t, sample[0], 1.0)
		assert.Equal(t, sample[0], sample[1])
	}
}

func TestOscillatorRejectsInvalidConfiguration(t *testing.T) {
	_, err := Oscillator(48_000, Waveform(99), 440)
	assert.Error(t, err)
	_, err = Sine(48_000, -1)
	assert.Error(t, err)
	_, err = Sine(0, 440)
	assert.Error(t, err)
	_, err = Sine(48_000, 24_000)
	assert.Error(t, err)
}

func BenchmarkOscillatorStream(b *testing.B) {
	for waveform := WaveSine; waveform <= WaveSaw; waveform++ {
		b.Run(waveformName(waveform), func(b *testing.B) {
			stream, err := Oscillator(DefaultSampleRate, waveform, 440)
			require.NoError(b, err)
			samples := make([][2]float64, defaultPeriodSize)
			b.SetBytes(int64(len(samples) * 16))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				stream.Stream(samples)
			}
		})
	}
}

func waveformName(waveform Waveform) string {
	return []string{"sine", "square", "triangle", "saw"}[waveform]
}
