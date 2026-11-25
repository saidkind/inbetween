package media

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"

	"inbetween/internal/httpx"
)

func TestMKVConversion(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires FFmpeg")
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=s=64x48:r=10",
		"-f", "lavfi", "-i", "sine=frequency=440", "-t", "0.5", "-c:v", "mpeg4", "-c:a", "ac3", "-f", "matroska", source)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %s, %v", out, err)
	}
	if err := PrepareVideo(context.Background(), dir, "clip.mkv"); err != nil {
		t.Fatal(err)
	}
	info, err := probe(context.Background(), filepath.Join(dir, "video.mp4"), "mov", false)
	if err != nil {
		t.Fatal(err)
	}
	if v, a := info.primary("video"), info.primary("audio"); v == nil || v.Codec != "h264" || a == nil || a.Codec != "aac" {
		t.Fatalf("unexpected streams: %+v", info.Streams)
	}
}

func TestMissingMovieHeader(t *testing.T) {
	dir := t.TempDir()
	err := SaveMovie(filepath.Join(dir, "source"), "partial.MKV", bytes.NewReader(make([]byte, 32)), 1<<30)
	var bad httpx.InputError
	if !errors.As(err, &bad) || bad.Error() != incompleteMedia {
		t.Fatalf("expected an incomplete movie error, got %v", err)
	}
}
