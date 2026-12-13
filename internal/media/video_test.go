package media

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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
	if err := PrepareVideo(context.Background(), dir, "clip.mkv", true); err != nil {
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

func TestEncoderSelection(t *testing.T) {
	// The first hardware encoder that proves itself wins.
	if chosen := pickEncoder(func(e videoEncoder) bool { return e.name == "h264_nvenc" }); chosen.name != "h264_nvenc" {
		t.Fatalf("picked %s", chosen.name)
	}
	// A driver that advertises the encoder but cannot deliver one is skipped.
	broken := pickEncoder(func(e videoEncoder) bool { return e.name != "h264_amf" })
	if broken.name != "h264_nvenc" {
		t.Fatalf("picked %s after the first candidate failed", broken.name)
	}
	// No hardware at all falls back to the software encoder.
	if fallback := pickEncoder(func(videoEncoder) bool { return false }); fallback.name != "libx264" {
		t.Fatalf("fallback picked %s", fallback.name)
	}
	// Software encoding uses every core: four threads left half the CPU idle.
	if !strings.Contains(strings.Join(libx264.quality, " "), "-threads:v 0") {
		t.Fatalf("software encoder is thread limited: %v", libx264.quality)
	}
}

func TestHEVCPrefersHardwareThenHighQualityH264(t *testing.T) {
	encoder := encoderForVideo(context.Background(), "hevc")
	if encoder.name != libx264.name {
		// A working GPU is the whole point: it turns a ninety minute software
		// encode into a quarter of an hour.
		return
	}
	if !slices.Equal(encoder.quality, []string{"-threads:v", "0", "-preset", "slow", "-crf", "16"}) {
		t.Fatalf("unexpected HEVC fallback settings: %+v", encoder)
	}
}

func TestHEVCPlaybackFormats(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires FFmpeg")
	}
	encoders, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(encoders, []byte(" libx265 ")) {
		t.Skip("libx265 is needed to generate the HEVC fixture")
	}
	source := filepath.Join(t.TempDir(), "test.mkv")
	fixture := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=64x48:r=10",
		"-frames:v", "4", "-c:v", "libx265", "-pix_fmt", "yuv420p10le", source)
	if out, err := fixture.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		codec, pixels string
		keepHEVC      bool
	}{
		{"hevc", "yuv420p10le", true},
		{"h264", "yuv420p", false},
	} {
		t.Run(tc.codec, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "source"), data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := PrepareVideo(context.Background(), dir, "test.mkv", tc.keepHEVC); err != nil {
				t.Fatal(err)
			}
			info, err := probe(context.Background(), filepath.Join(dir, "video.mp4"), "mov", true)
			if err != nil {
				t.Fatal(err)
			}
			if v := info.primary("video"); v == nil || v.Codec != tc.codec || v.Pixels != tc.pixels || v.Frames != "4" {
				t.Fatalf("unexpected output: %+v", v)
			}
			if tc.keepHEVC {
				digest := func(file string) string {
					t.Helper()
					out, err := exec.Command("ffmpeg", "-v", "error", "-i", file, "-map", "0:v:0", "-f", "hash", "-").Output()
					if err != nil {
						t.Fatal(err)
					}
					return string(out)
				}
				if digest(source) != digest(filepath.Join(dir, "video.mp4")) {
					t.Fatal("remux changed the decoded video frames")
				}
			}
		})
	}
}

func TestUnknownHardwareEncoderIsRejected(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires FFmpeg")
	}
	if encoderWorks(context.Background(), videoEncoder{name: "h264_nonexistent"}) {
		t.Fatal("accepted an encoder that cannot exist")
	}
}
