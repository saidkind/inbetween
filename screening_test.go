package main

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSubtitleTiming(t *testing.T) {
	const srt = "\ufeff1\r\n00:00:01,500 --> 00:00:03,250\r\n上面一行\r\n下面一行\r\n"
	got, err := normalizeSubtitles([]byte(srt), false)
	if err != nil || got != "WEBVTT\n\n00:00:01.500 --> 00:00:03.250\n上面一行\n下面一行\n\n" {
		t.Fatalf("conversion = %q, %v", got, err)
	}
	const vtt = "WEBVTT\n\nNOTE comment\n\nspeaker\n01:02.000 --> 01:04.000 align:start\nspeech\n"
	got, err = normalizeSubtitles([]byte(vtt), true)
	if err != nil || !strings.Contains(got, "speaker\n00:01:02.000 --> 00:01:04.000 align:start\nspeech") {
		t.Fatalf("cue settings = %q, %v", got, err)
	}
	if _, err := normalizeSubtitles([]byte("00:00:02,000 --> 00:00:01,000\ntext"), false); err == nil {
		t.Fatal("accepted reversed timestamps")
	}
}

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

func TestFailedPairLeavesLibraryEmpty(t *testing.T) {
	l := library{t.TempDir()}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	video, _ := form.CreateFormFile("video", "clip.mp4")
	video.Write([]byte("\x00\x00\x00\x18ftypisom"))
	subtitle, _ := form.CreateFormFile("subtitle", "dialog.srt")
	subtitle.Write([]byte("invalid"))
	form.Close()
	req := httptest.NewRequest("POST", "/api/movies", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	rec := httptest.NewRecorder()
	l.upload(rec, req)
	files, err := os.ReadDir(l.dir)
	if err != nil || rec.Code != http.StatusBadRequest || len(files) != 0 {
		t.Fatalf("failed upload returned %d, library entries %v, error %v", rec.Code, files, err)
	}
}
