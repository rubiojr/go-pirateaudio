package main

import (
	"bytes"
	"image"
	"math"
	"testing"
	"time"

	"github.com/rubiojr/go-pirateaudio/audio"
)

func TestNotePulse(t *testing.T) {
	pressed := time.Unix(100, 0)
	tests := []struct {
		name string
		at   time.Time
		want float64
	}{
		{name: "before press", at: pressed.Add(-time.Millisecond), want: 0},
		{name: "at press", at: pressed, want: 1},
		{name: "halfway", at: pressed.Add(animationDuration / 2), want: 0.25},
		{name: "finished", at: pressed.Add(animationDuration), want: 0},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := notePulse(pressed, test.at); math.Abs(got-test.want) > 0.0001 {
				t.Fatalf("notePulse() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestDrawSynthFrame(t *testing.T) {
	now := time.Unix(100, 0)
	idle := drawSynthFrame(visualState{latest: -1, sampleRate: int(audio.DefaultSampleRate)}, now)
	activeState := visualState{latest: 1, sampleRate: int(audio.DefaultSampleRate)}
	activeState.pressed[1] = now
	active := drawSynthFrame(activeState, now)

	wantBounds := image.Rect(0, 0, displaySize, displaySize)
	if idle.Bounds() != wantBounds {
		t.Fatalf("frame bounds = %v, want %v", idle.Bounds(), wantBounds)
	}
	if bytes.Equal(idle.Pix, active.Pix) {
		t.Fatal("active frame is identical to idle frame")
	}
	if idle.RGBAAt(100, 170) == active.RGBAAt(100, 170) {
		t.Fatal("active note pad did not change color")
	}
	if idle.RGBAAt(36, 170) != active.RGBAAt(36, 170) {
		t.Fatal("inactive note pad changed color")
	}
	for noteIndex := range synthNotes {
		state := visualState{latest: noteIndex, sampleRate: int(audio.DefaultSampleRate)}
		state.pressed[noteIndex] = now
		frame := drawSynthFrame(state, now)
		padCenterX := 12 + noteIndex*55 + 24
		if idle.RGBAAt(padCenterX, 170) == frame.RGBAAt(padCenterX, 170) {
			t.Errorf("note %d pad did not change color", noteIndex)
		}
	}
	for offset := 3; offset < len(active.Pix); offset += 4 {
		if active.Pix[offset] != 255 {
			t.Fatalf("pixel %d alpha = %d, want 255", offset/4, active.Pix[offset])
		}
	}
}

func TestRecordVisualEvent(t *testing.T) {
	current := visualState{latest: -1}
	now := time.Unix(100, 0)
	if recordVisualEvent(&current, -1, now) {
		t.Fatal("invalid event was recorded")
	}
	if !recordVisualEvent(&current, 2, now) {
		t.Fatal("valid event was not recorded")
	}
	if current.latest != 2 || current.pressed[2] != now {
		t.Fatalf("recorded state = %+v", current)
	}
}

func TestSynthRendererRestoresBackground(t *testing.T) {
	now := time.Unix(100, 0)
	idleState := visualState{latest: -1, sampleRate: int(audio.DefaultSampleRate)}
	renderer := newSynthRenderer()
	idle := append([]byte(nil), renderer.draw(idleState, now).Pix...)
	activeState := visualState{latest: 1, sampleRate: int(audio.DefaultSampleRate)}
	activeState.pressed[1] = now
	renderer.draw(activeState, now)
	restored := renderer.draw(idleState, now)
	if !bytes.Equal(idle, restored.Pix) {
		t.Fatal("idle frame retained pixels from active frame")
	}
}

func BenchmarkDrawSynthFrame(b *testing.B) {
	now := time.Unix(100, 0)
	current := visualState{latest: 1, sampleRate: int(audio.DefaultSampleRate)}
	current.pressed[1] = now
	renderer := newSynthRenderer()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		renderer.draw(current, now)
	}
}
