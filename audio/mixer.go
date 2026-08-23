package audio

import "github.com/gopxl/beep/v2"

const mixerChunkSize = 512

// reusableMixer mirrors the keep-alive behavior of beep.Mixer while retaining
// its temporary sample buffer. Its caller serializes all access.
type reusableMixer struct {
	streamers []beep.Streamer
	// Streamers must initialize every sample they report, so reuse needs no clear.
	scratch [mixerChunkSize][2]float64
}

func (m *reusableMixer) Len() int {
	return len(m.streamers)
}

func (m *reusableMixer) Add(streamers ...beep.Streamer) {
	m.streamers = append(m.streamers, streamers...)
}

func (m *reusableMixer) Clear() {
	for index := range m.streamers {
		m.streamers[index] = nil
	}
	m.streamers = m.streamers[:0]
}

func (m *reusableMixer) Stream(samples [][2]float64) (n int, ok bool) {
	for len(samples) > 0 {
		toStream := min(len(m.scratch), len(samples))
		clear(samples[:toStream])

		for index := 0; index < len(m.streamers); index++ {
			streamed, active := m.streamers[index].Stream(m.scratch[:toStream])
			for sample := range m.scratch[:streamed] {
				samples[sample][0] += m.scratch[sample][0]
				samples[sample][1] += m.scratch[sample][1]
			}
			if streamed < toStream || !active {
				if len(m.streamers) > 0 {
					last := len(m.streamers) - 1
					m.streamers[index] = m.streamers[last]
					m.streamers[last] = nil
					m.streamers = m.streamers[:last]
					index--
				}
			}
		}

		samples = samples[toStream:]
		n += toStream
	}
	return n, true
}

func (*reusableMixer) Err() error { return nil }

var _ beep.Streamer = (*reusableMixer)(nil)
