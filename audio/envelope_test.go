package audio

import (
	"fmt"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnvelopeAppliesADSR(t *testing.T) {
	stream, err := Envelope(
		constant([2]float64{1, 1}),
		10,
		600*time.Millisecond,
		ADSR{
			Attack:  200 * time.Millisecond,
			Decay:   200 * time.Millisecond,
			Sustain: 0.5,
			Release: 200 * time.Millisecond,
		},
	)
	require.NoError(t, err)
	samples := collectSamples(t, stream, 3)

	expected := []float64{0, 0.5, 1, 0.75, 0.5, 0.5, 0.5, 0.25}
	if assert.Len(t, samples, len(expected)) {
		for i, sample := range samples {
			assert.InDelta(t, expected[i], sample[0], 0.000001)
			assert.Equal(t, sample[0], sample[1])
		}
	}
}

func TestEnvelopeRejectsInvalidArguments(t *testing.T) {
	_, err := Envelope(constant([2]float64{}), 48_000, -time.Second, ADSR{})
	assert.Error(t, err)
	_, err = Envelope(constant([2]float64{}), 48_000, time.Second, ADSR{Sustain: 1.1})
	assert.Error(t, err)
	_, err = Envelope(nil, 48_000, time.Second, ADSR{})
	assert.Error(t, err)
}

func TestEnvelopeUsesBeepCompletionContract(t *testing.T) {
	stream, err := Envelope(constant([2]float64{1, 1}), 10, 100*time.Millisecond, ADSR{Sustain: 1})
	require.NoError(t, err)

	n, ok := stream.Stream(make([][2]float64, 1))
	assert.Equal(t, 1, n)
	assert.True(t, ok)
	n, ok = stream.Stream(make([][2]float64, 1))
	assert.Zero(t, n)
	assert.False(t, ok)
}

func TestEnvelopeReleaseStartsAtCurrentPhaseLevel(t *testing.T) {
	tests := []struct {
		name     string
		gate     time.Duration
		envelope ADSR
		expected []float64
	}{
		{
			name:     "attack",
			gate:     100 * time.Millisecond,
			envelope: ADSR{Attack: time.Second, Sustain: 0.5, Release: 200 * time.Millisecond},
			expected: []float64{0, 0.1, 0.05},
		},
		{
			name:     "decay",
			gate:     400 * time.Millisecond,
			envelope: ADSR{Attack: 200 * time.Millisecond, Decay: 400 * time.Millisecond, Sustain: 0.5, Release: 200 * time.Millisecond},
			expected: []float64{0, 0.5, 1, 0.875, 0.75, 0.375},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stream, err := Envelope(constant([2]float64{1, 1}), 10, test.gate, test.envelope)
			require.NoError(t, err)
			samples := collectSamples(t, stream, 3)
			if assert.Len(t, samples, len(test.expected)) {
				for index, expected := range test.expected {
					assert.InDelta(t, expected, samples[index][0], 0.000001)
				}
			}
		})
	}
}

func TestEnvelopeIsIndependentOfBufferSize(t *testing.T) {
	create := func(t *testing.T) beep.Streamer {
		t.Helper()
		stream, err := Envelope(
			constant([2]float64{1, 1}),
			10,
			600*time.Millisecond,
			ADSR{Attack: 200 * time.Millisecond, Decay: 200 * time.Millisecond, Sustain: 0.5, Release: 200 * time.Millisecond},
		)
		require.NoError(t, err)
		return stream
	}
	want := collectSamples(t, create(t), 8)
	for _, bufferSize := range []int{1, 3, 7} {
		t.Run(fmt.Sprintf("buffer_%d", bufferSize), func(t *testing.T) {
			assert.Equal(t, want, collectSamples(t, create(t), bufferSize))
		})
	}
}

func TestEnvelopeHandlesZeroLengthPhases(t *testing.T) {
	stream, err := Envelope(
		constant([2]float64{1, 1}),
		10,
		200*time.Millisecond,
		ADSR{Sustain: 0.5},
	)
	require.NoError(t, err)
	assert.Equal(t, [][2]float64{{0.5, 0.5}, {0.5, 0.5}}, collectSamples(t, stream, 2))

	stream, err = Envelope(
		constant([2]float64{1, 1}),
		10,
		0,
		ADSR{Attack: time.Second, Sustain: 0.5, Release: 200 * time.Millisecond},
	)
	require.NoError(t, err)
	assert.Equal(t, [][2]float64{{}, {}}, collectSamples(t, stream, 2))
}

func BenchmarkEnvelopeStream(b *testing.B) {
	stages := []struct {
		name     string
		position int
	}{
		{name: "attack", position: 0},
		{name: "decay", position: int(DefaultSampleRate)},
		{name: "sustain", position: int(DefaultSampleRate) * 2},
		{name: "release", position: int(DefaultSampleRate) * 3},
	}
	for _, stage := range stages {
		b.Run(stage.name, func(b *testing.B) {
			stream, err := Envelope(
				constant([2]float64{1, 1}),
				DefaultSampleRate,
				3*time.Second,
				ADSR{Attack: time.Second, Decay: time.Second, Sustain: 0.5, Release: time.Second},
			)
			require.NoError(b, err)
			envelope := stream.(*envelopeStreamer)
			samples := make([][2]float64, defaultPeriodSize)
			envelope.position = stage.position
			envelope.remaining = int(DefaultSampleRate)*4 - stage.position
			n, ok := envelope.Stream(samples)
			require.Equal(b, len(samples), n)
			require.True(b, ok)
			b.SetBytes(int64(len(samples) * 16))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				envelope.position = stage.position
				envelope.remaining = int(DefaultSampleRate)*4 - stage.position
				envelope.done = false
				envelope.Stream(samples)
			}
		})
	}
}
