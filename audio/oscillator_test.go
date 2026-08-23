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
