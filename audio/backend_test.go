package audio

import (
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gen2brain/alsa"
	"github.com/gopxl/beep/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMixerPlayerStreamsFiniteSource(t *testing.T) {
	player := testMixerPlayer(beep.Take(2, constant([2]float64{1, -0.5})), 0.5)
	samples := make([][2]float64, 4)

	n, ok := player.Stream(samples)

	assert.Equal(t, 2, n)
	assert.True(t, ok)
	assert.Equal(t, [2]float64{0.5, -0.25}, samples[0])
	assert.Equal(t, [2]float64{0.5, -0.25}, samples[1])
	player.complete(nil)
	assert.NoError(t, player.Err())
	select {
	case <-player.Done():
	default:
		t.Fatal("player did not finish")
	}
}

func TestMixerPlayerRampsVolume(t *testing.T) {
	player := testMixerPlayer(constant([2]float64{1, 1}), 0)
	player.currentVolume = 1
	samples := make([][2]float64, 4)

	n, ok := player.Stream(samples)

	assert.Equal(t, 4, n)
	assert.True(t, ok)
	assert.Equal(t, [][2]float64{
		{0.75, 0.75},
		{0.5, 0.5},
		{0.25, 0.25},
		{},
	}, samples)
}

func TestMixerPlayerKeepsStableVolume(t *testing.T) {
	tests := []struct {
		name     string
		volume   float64
		expected [2]float64
	}{
		{name: "unity", volume: 1, expected: [2]float64{1, -0.5}},
		{name: "attenuated", volume: 0.5, expected: [2]float64{0.5, -0.25}},
		{name: "muted", volume: 0, expected: [2]float64{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			player := testMixerPlayer(constant([2]float64{1, -0.5}), test.volume)
			samples := make([][2]float64, 1)

			n, ok := player.Stream(samples)

			assert.Equal(t, 1, n)
			assert.True(t, ok)
			assert.Equal(t, test.expected, samples[0])
		})
	}
}

func TestMixerPlayerStopRampsToSilence(t *testing.T) {
	player := testMixerPlayer(constant([2]float64{1, 1}), 1)
	player.Stop()
	samples := make([][2]float64, 4)

	n, ok := player.Stream(samples)

	assert.Equal(t, 4, n)
	assert.True(t, ok)
	assert.Equal(t, [][2]float64{
		{0.75, 0.75},
		{0.5, 0.5},
		{0.25, 0.25},
		{},
	}, samples)
	player.complete(nil)
	select {
	case <-player.Done():
	default:
		t.Fatal("player did not finish")
	}
}

func TestMixerPlayersMixAndClip(t *testing.T) {
	output := &alsaOutput{players: make(map[*mixerPlayer]struct{})}
	_, err := output.Play(constant([2]float64{0.75, -0.75}), 1)
	require.NoError(t, err)
	_, err = output.Play(constant([2]float64{0.75, -0.75}), 1)
	require.NoError(t, err)
	samples := make([][2]float64, 1)

	output.mixMu.Lock()
	output.mixer.Stream(samples)
	output.mixMu.Unlock()

	assert.Equal(t, int32(math.MaxInt32), sampleToInt32(samples[0][0]))
	assert.Equal(t, int32(math.MinInt32), sampleToInt32(samples[0][1]))
}

func TestMixerPreservesBeepChunkSize(t *testing.T) {
	source := &recordingStreamer{}
	output := &alsaOutput{players: make(map[*mixerPlayer]struct{})}
	_, err := output.Play(source, 1)
	require.NoError(t, err)

	output.mixMu.Lock()
	n, ok := output.mixer.Stream(make([][2]float64, mixerChunkSize*2+1))
	output.mixMu.Unlock()

	assert.Equal(t, mixerChunkSize*2+1, n)
	assert.True(t, ok)
	assert.Equal(t, []int{mixerChunkSize, mixerChunkSize, 1}, source.sizes)
}

func TestMixerToleratesClearToEmptyDuringStream(t *testing.T) {
	var mixer reusableMixer
	mixer.Add(&clearingStreamer{mixer: &mixer})

	assert.NotPanics(t, func() {
		mixer.Stream(make([][2]float64, 1))
	})
	assert.Zero(t, mixer.Len())
}

func TestOutputPeriodSize(t *testing.T) {
	periodSize, err := outputPeriodSize(DefaultOptions)
	require.NoError(t, err)
	assert.Equal(t, uint32(defaultPeriodSize), periodSize)

	options := DefaultOptions
	options.BufferSize = 40 * time.Millisecond
	periodSize, err = outputPeriodSize(options)
	require.NoError(t, err)
	assert.Equal(t, uint32(480), periodSize)

	options.BufferSize = time.Millisecond
	_, err = outputPeriodSize(options)
	assert.Error(t, err)
}

func TestOutputConfig(t *testing.T) {
	config, err := outputConfig(DefaultOptions)
	require.NoError(t, err)
	assert.Equal(t, uint32(defaultPeriodSize), config.PeriodSize)
	assert.Equal(t, uint32(defaultPeriodCount), config.PeriodCount)
	assert.Equal(t, uint32(defaultPeriodSize), config.StartThreshold)
	assert.Equal(t, uint32(defaultPeriodSize*defaultPeriodCount), config.StopThreshold)
	assert.Equal(t, uint32(defaultPeriodSize*(defaultPeriodCount-1)), config.SilenceThreshold)
	assert.Equal(t, config.SilenceThreshold, config.SilenceSize)
	assert.Equal(t, alsa.SNDRV_PCM_FORMAT_S32_LE, config.Format)
}

func TestALSAOutputRendersAndFinishesPlayer(t *testing.T) {
	pcm := &fakePCM{periodSize: 2}
	output := newALSAOutput(pcm)
	t.Cleanup(func() { require.NoError(t, output.Suspend()) })
	player, err := output.Play(beep.Take(2, constant([2]float64{1, -1})), 0.5)
	require.NoError(t, err)

	require.Eventually(t, pcm.hasAudio, time.Second, time.Millisecond)
	select {
	case <-player.Done():
	case <-time.After(time.Second):
		t.Fatal("player did not finish")
	}
	assert.NoError(t, player.Err())
}

func TestWritePeriodRetriesInterruptedPartialWrite(t *testing.T) {
	calls := 0
	pcm := &fakePCM{periodSize: 4}
	pcm.writeFunc = func(data any) (int, error) {
		calls++
		samples := data.([]int32)
		if calls == 1 {
			assert.Len(t, samples, 8)
			return 1, syscall.EINTR
		}
		assert.Len(t, samples, 6)
		return 3, nil
	}

	written, err := writePeriod(pcm, make([]int32, 8))
	require.NoError(t, err)
	assert.Equal(t, 4, written)
	assert.Equal(t, 2, calls)
}

func TestWritePeriodStopsAfterInterruptedWritesWithoutProgress(t *testing.T) {
	calls := 0
	pcm := &fakePCM{periodSize: 1}
	pcm.writeFunc = func(any) (int, error) {
		calls++
		return 0, syscall.EINTR
	}

	written, err := writePeriod(pcm, make([]int32, outputChannels))

	assert.Zero(t, written)
	assert.ErrorIs(t, err, io.ErrNoProgress)
	assert.Equal(t, maxTransientWrites, calls)
}

func TestWritePeriodWaitsAfterWouldBlock(t *testing.T) {
	writes := 0
	waits := 0
	pcm := &fakePCM{periodSize: 1}
	pcm.writeFunc = func(any) (int, error) {
		writes++
		if writes == 1 {
			return 0, syscall.EAGAIN
		}
		return 1, nil
	}
	pcm.waitFunc = func(timeout int) (bool, error) {
		waits++
		assert.Equal(t, pcmWaitTimeoutMS, timeout)
		return true, nil
	}

	written, err := writePeriod(pcm, make([]int32, outputChannels))

	require.NoError(t, err)
	assert.Equal(t, 1, written)
	assert.Equal(t, 2, writes)
	assert.Equal(t, 1, waits)
}

func TestWritePeriodRecoversXrunReportedByWait(t *testing.T) {
	writes := 0
	pcm := &fakePCM{periodSize: 1}
	pcm.writeFunc = func(any) (int, error) {
		writes++
		if writes == 1 {
			return 0, syscall.EAGAIN
		}
		return 1, nil
	}
	pcm.waitFunc = func(int) (bool, error) {
		return false, fmt.Errorf("stream xrun: %w", syscall.EPIPE)
	}

	written, err := writePeriod(pcm, make([]int32, outputChannels))

	require.NoError(t, err)
	assert.Equal(t, 1, written)
	assert.Equal(t, 1, pcm.prepareCalls)
}

func TestALSAOutputPropagatesWriteFailure(t *testing.T) {
	writeErr := errors.New("write failed")
	allowWrite := make(chan struct{})
	pcm := &fakePCM{periodSize: 2}
	pcm.writeFunc = func(any) (int, error) {
		<-allowWrite
		return 0, writeErr
	}
	output := newALSAOutput(pcm)
	player, err := output.Play(constant([2]float64{1, 1}), 1)
	require.NoError(t, err)
	close(allowWrite)

	require.Eventually(t, func() bool { return output.Err() != nil }, time.Second, time.Millisecond)
	select {
	case <-player.Done():
	case <-time.After(time.Second):
		t.Fatal("player did not finish")
	}
	assert.ErrorIs(t, output.Err(), writeErr)
	assert.ErrorIs(t, player.Err(), writeErr)
	require.NoError(t, output.Suspend())
}

func TestALSAOutputReportsFailureWritingFinalPeriod(t *testing.T) {
	writeErr := errors.New("final write failed")
	pcm := &fakePCM{periodSize: 2}
	pcm.writeFunc = func(data any) (int, error) {
		samples := data.([]int32)
		for _, sample := range samples {
			if sample != 0 {
				return 0, writeErr
			}
		}
		time.Sleep(100 * time.Microsecond)
		return len(samples) / outputChannels, nil
	}
	output := newALSAOutput(pcm)
	player, err := output.Play(beep.Take(2, constant([2]float64{1, 1})), 1)
	require.NoError(t, err)

	select {
	case <-player.Done():
	case <-time.After(time.Second):
		t.Fatal("player did not finish")
	}
	assert.ErrorIs(t, player.Err(), writeErr)
	require.NoError(t, output.Suspend())
}

func TestSampleToInt32(t *testing.T) {
	assert.Equal(t, int32(math.MinInt32), sampleToInt32(-2))
	assert.Equal(t, int32(math.MaxInt32), sampleToInt32(2))
	assert.Zero(t, sampleToInt32(math.NaN()))
	assert.Zero(t, sampleToInt32(0))
}

func BenchmarkMixerStream(b *testing.B) {
	for _, voices := range []int{1, 4} {
		b.Run(fmt.Sprintf("%d_voice", voices), func(b *testing.B) {
			b.Run("beep", func(b *testing.B) {
				benchmarkMixerStream(b, &beep.Mixer{}, voices)
			})
			b.Run("reusable", func(b *testing.B) {
				benchmarkMixerStream(b, &reusableMixer{}, voices)
			})
		})
	}
}

func BenchmarkMixerPlayerVolume(b *testing.B) {
	tests := []struct {
		name          string
		volume        float64
		currentVolume float64
		ramping       bool
	}{
		{name: "unity", volume: 1, currentVolume: 1},
		{name: "attenuated", volume: 0.2, currentVolume: 0.2},
		{name: "ramping", volume: 1, currentVolume: 0, ramping: true},
	}
	for _, test := range tests {
		b.Run(test.name, func(b *testing.B) {
			player := testMixerPlayer(constant([2]float64{0.5, -0.5}), test.volume)
			player.currentVolume = test.currentVolume
			samples := make([][2]float64, defaultPeriodSize)
			n, ok := player.Stream(samples)
			require.Equal(b, len(samples), n)
			require.True(b, ok)
			b.SetBytes(int64(len(samples) * 16))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if test.ramping {
					player.currentVolume = test.currentVolume
				}
				player.Stream(samples)
			}
		})
	}
}

type streamMixer interface {
	Add(...beep.Streamer)
	Stream([][2]float64) (int, bool)
}

func benchmarkMixerStream(b *testing.B, mixer streamMixer, voices int) {
	for range voices {
		mixer.Add(testMixerPlayer(constant([2]float64{0.5, -0.5}), 0.2))
	}
	samples := make([][2]float64, defaultPeriodSize)
	b.SetBytes(int64(len(samples) * 16))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		mixer.Stream(samples)
	}
}

func testMixerPlayer(stream beep.Streamer, volume float64) *mixerPlayer {
	output := &alsaOutput{players: make(map[*mixerPlayer]struct{})}
	player := &mixerPlayer{
		output:        output,
		source:        stream,
		volume:        volume,
		currentVolume: volume,
		done:          make(chan struct{}),
	}
	output.players[player] = struct{}{}
	return player
}

type fakePCM struct {
	mu           sync.Mutex
	periodSize   uint32
	writes       [][]int32
	writeFunc    func(any) (int, error)
	waitFunc     func(int) (bool, error)
	prepareCalls int
}

type recordingStreamer struct {
	sizes []int
}

func (s *recordingStreamer) Stream(samples [][2]float64) (int, bool) {
	s.sizes = append(s.sizes, len(samples))
	return len(samples), true
}

func (*recordingStreamer) Err() error { return nil }

type clearingStreamer struct {
	mixer *reusableMixer
}

func (s *clearingStreamer) Stream([][2]float64) (int, bool) {
	s.mixer.Clear()
	return 0, false
}

func (*clearingStreamer) Err() error { return nil }

func (p *fakePCM) Write(data any) (int, error) {
	if p.writeFunc != nil {
		return p.writeFunc(data)
	}
	samples := append([]int32(nil), data.([]int32)...)
	p.mu.Lock()
	p.writes = append(p.writes, samples)
	p.mu.Unlock()
	time.Sleep(100 * time.Microsecond)
	return len(samples) / outputChannels, nil
}

func (p *fakePCM) Stop() error        { return nil }
func (p *fakePCM) Close() error       { return nil }
func (p *fakePCM) PeriodSize() uint32 { return p.periodSize }
func (p *fakePCM) Prepare() error {
	p.prepareCalls++
	return nil
}
func (p *fakePCM) Wait(timeout int) (bool, error) {
	if p.waitFunc != nil {
		return p.waitFunc(timeout)
	}
	return true, nil
}

func (p *fakePCM) hasAudio() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, write := range p.writes {
		for _, sample := range write {
			if sample != 0 {
				return true
			}
		}
	}
	return false
}
