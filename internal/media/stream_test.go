package media

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func sampleMovie(t *testing.T, dir string) {
	t.Helper()
	out := filepath.Join(dir, "video.mp4")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=s=320x180:r=24:d=7",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=7",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-movflags", "+faststart", out)
	if err := cmd.Run(); err != nil {
		t.Skipf("ffmpeg unavailable: %v", err)
	}
}

func TestPrepareStreamSplitsAndDescribesTheMovie(t *testing.T) {
	dir := t.TempDir()
	sampleMovie(t, dir)
	info, err := PrepareStream(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Segments) == 0 {
		t.Fatal("no segments")
	}
	total := info.Duration()
	if total < 6 || total > 9 {
		t.Fatalf("total duration %.2f", total)
	}
	if !strings.HasPrefix(info.Codecs, "avc1.") || !strings.Contains(info.Codecs, "mp4a.40.2") {
		t.Fatalf("codecs: %q", info.Codecs)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "stream"))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, entry := range entries {
		names[entry.Name()] = true
	}
	if !names["init.mp4"] || !names["index.json"] || !names["seg00000.m4s"] {
		t.Fatalf("stream files: %v", names)
	}
	data, err := os.ReadFile(filepath.Join(dir, "stream", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var stored StreamInfo
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Codecs != info.Codecs || len(stored.Segments) != len(info.Segments) {
		t.Fatalf("index.json mismatch: %+v", stored)
	}
}

func TestReadCodecsRejectsUnknownInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "init.mp4")
	if err := os.WriteFile(path, []byte("nothing here"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readCodecs(path); err == nil {
		t.Fatal("expected an error for a file without codec records")
	}
}
