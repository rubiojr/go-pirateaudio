package audio

import (
	"testing"

	"github.com/gopxl/beep/v2"
	"github.com/stretchr/testify/require"
)

func collectSamples(t *testing.T, stream beep.Streamer, bufferSize int) [][2]float64 {
	t.Helper()
	var samples [][2]float64
	buffer := make([][2]float64, bufferSize)
	for {
		n, ok := stream.Stream(buffer)
		require.GreaterOrEqual(t, n, 0)
		require.LessOrEqual(t, n, len(buffer))
		samples = append(samples, buffer[:n]...)
		if !ok || n < len(buffer) {
			require.NoError(t, stream.Err())
			return samples
		}
		require.NotZero(t, n, "stream made no progress")
	}
}

func constant(sample [2]float64) beep.Streamer {
	return beep.StreamerFunc(func(samples [][2]float64) (int, bool) {
		for i := range samples {
			samples[i] = sample
		}
		return len(samples), true
	})
}
