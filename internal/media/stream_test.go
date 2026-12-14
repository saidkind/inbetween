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

func sampleMovie(t *testing.T, dir, encoder, pixels, tag string) {
	t.Helper()
	out := filepath.Join(dir, "video.mp4")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=s=320x180:r=24:d=7",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=7",
		"-c:v", encoder, "-preset", "ultrafast", "-g", "144", "-pix_fmt", pixels, "-tag:v", tag,
		"-c:a", "aac", "-movflags", "+faststart", out)
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("creating sample: %v: %s", err, data)
	}
}

func TestPrepareStreamSplitsAndDescribesTheMovie(t *testing.T) {
	encoders, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output()
	if err != nil {
		t.Skip("requires FFmpeg")
	}
	for _, tc := range []struct{ encoder, pixels, tag string }{
		{"libx264", "yuv420p", "avc1"},
		{"libx265", "yuv420p10le", "hvc1"},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			if !strings.Contains(string(encoders), " "+tc.encoder+" ") {
				t.Skipf("requires %s to generate the sample", tc.encoder)
			}
			dir := t.TempDir()
			sampleMovie(t, dir, tc.encoder, tc.pixels, tc.tag)
			info, err := PrepareStream(context.Background(), dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(info.Segments) < 2 {
				t.Fatal("expected at least two segments")
			}
			total := info.Duration()
			if total < 6 || total > 9 {
				t.Fatalf("total duration %.2f", total)
			}
			if !strings.HasPrefix(info.Codecs, tc.tag+".") || !strings.Contains(info.Codecs, "mp4a.40.2") {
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
			playlist, err := os.ReadFile(filepath.Join(dir, "stream", "index.m3u8"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(playlist), `#EXT-X-MAP:URI="init.mp4"`) {
				t.Fatalf("expected a relative init segment in playlist: %s", playlist)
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
		})
	}
}

func TestPrepareStreamDoesNotRecreateDeletedMovie(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deleted")
	if _, err := PrepareStream(context.Background(), dir); !os.IsNotExist(err) {
		t.Fatalf("expected missing movie, got %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("preparing a deleted movie recreated its directory")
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
