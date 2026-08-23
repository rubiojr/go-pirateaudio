package audio

import (
	"testing"
	"time"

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
