package server

import (
	"testing"
	"time"
)

func TestSharedPlaybackAndOffset(t *testing.T) {
	rm := &room{}
	base := time.Unix(0, 0)
	run := func(action string, value float64, after time.Duration) {
		t.Helper()
		if err := rm.apply(command{Action: action, Value: &value}, base.Add(after)); err != nil {
			t.Fatal(err)
		}
	}
	run("play", 0, 0)
	run("shift", -0.5, time.Second)
	run("shift", -0.5, time.Second)
	state := rm.state(base.Add(2 * time.Second))
	if state.Position != 2 || state.Offset != -1 || !state.Playing {
		t.Fatalf("running state = %+v", state)
	}
	run("seek", 7, 2*time.Second)
	run("ended", 60, 3*time.Second)
	run("pause", 0, 4*time.Second)
	run("offset", 0, 5*time.Second)
	state = rm.state(base.Add(20 * time.Second))
	if state.Playing || state.Position != 9 || state.Offset != 0 {
		t.Fatalf("paused state = %+v", state)
	}
}
