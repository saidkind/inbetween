package media

import (
	"context"
	"encoding/binary"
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

func TestMigrateVideoIndexesOnePlayableFile(t *testing.T) {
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
			if err := MigrateVideo(context.Background(), dir); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "video.mp4")
			info, err := ReadStream(path)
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
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 || entries[0].Name() != "video.mp4" {
				t.Fatalf("extra files %v, %v", entries, err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Size != int64(len(data)) || string(data[info.InitSize+4:info.InitSize+8]) != "sidx" {
				t.Fatal("unexpected init or file length")
			}
			var end int64
			for i, frag := range info.Segments {
				if i > 0 && frag.Offset != end {
					t.Fatal("non-contiguous ranges")
				}
				end = frag.Offset + frag.Size
				part := data[frag.Offset:end]
				moof := binary.BigEndian.Uint32(part)
				if string(part[4:8]) != "moof" || string(part[moof+4:moof+8]) != "mdat" || int64(moof+binary.BigEndian.Uint32(part[moof:])) != frag.Size {
					t.Fatalf("wrong byte range for fragment %d", i)
				}
			}
			before, _ := os.Stat(path)
			if err := MigrateVideo(context.Background(), dir); err != nil {
				t.Fatal(err)
			}
			after, _ := os.Stat(path)
			if !os.SameFile(before, after) {
				t.Fatal("second migration rewrote file")
			}
			if err := os.Truncate(path, end-1); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadStream(path); err == nil {
				t.Fatal("accepted truncated movie")
			}
		})
	}
}

func TestFailedMigrationLeavesMovieUnchanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "video.mp4")
	if err := os.WriteFile(path, []byte("bad input"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := MigrateVideo(context.Background(), dir); err == nil {
		t.Fatal("expected invalid movie error")
	}
	files, _ := os.ReadDir(dir)
	data, _ := os.ReadFile(path)
	if len(files) != 1 || string(data) != "bad input" {
		t.Fatal("failed migration changed the original")
	}
}

func TestReadIndexV0OffsetAndTiming(t *testing.T) {
	var b [48]byte
	be := binary.BigEndian
	be.PutUint32(b[8:], 1000)
	be.PutUint32(b[12:], 83)
	be.PutUint32(b[16:], 44)
	be.PutUint16(b[22:], 2)
	be.PutUint32(b[24:], 500)
	be.PutUint32(b[28:], 6000)
	be.PutUint32(b[36:], 350)
	be.PutUint32(b[40:], 3900)
	segments, duration, err := readIndex(b[:], 1<<33, 1<<34)
	if err != nil || segments[0].Offset != 1<<33+44 || segments[1].Offset != 1<<33+544 || segments[0].Duration != 6.083 || duration != 9.983 {
		t.Fatalf("%v, %v", segments, err)
	}
	for _, n := range []int{0, 8, 16, 23, 24, 40, 47} {
		if _, _, err := readIndex(b[:n], 0, 2048); err == nil {
			t.Fatal("accepted short index")
		}
	}
	b[24] |= 0x80
	if _, _, err := readIndex(b[:], 0, 2048); err == nil {
		t.Fatal("accepted nested index")
	}
}

func TestReadCodecsRejectsUnknownInput(t *testing.T) {
	if _, err := readCodecs([]byte("nothing here")); err == nil {
		t.Fatal("expected an error for a file without codec records")
	}
}
