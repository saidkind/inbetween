package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func TestQualityTiers(t *testing.T) {
	options := profiles(1920, 800, 1950000, "1:1", false)
	if len(options) != 3 || options[0].ID != "original" || options[1] != (Quality{"1500", 1280, 534, 1500000}) || options[2].ID != "800" {
		t.Fatalf("unexpected letterbox tiers: %+v", options)
	}
	wide := profiles(1920, 1040, 2445312, "481:480", false)
	if len(wide) != 4 || wide[1] != (Quality{"2000", 1280, 692, 2000000}) {
		t.Fatalf("display aspect ratio changed: %+v", wide)
	}
	if low := profiles(640, 360, 500000, "", true); len(low) != 2 || low[1].ID != "800" || low[0].Bitrate != 500000 {
		t.Fatal(low)
	}
	if len(profiles(640, 360, 850000, "", false)) != 1 {
		t.Fatal("offered a tier too close to the original")
	}
	for _, q := range profiles(640, 360, 10000000, "0:1", false) {
		if q.Width != 640 || q.Height != 360 {
			t.Fatalf("upscaled: %+v", q)
		}
	}
}

func qualitySample(t *testing.T, audio bool) string {
	t.Helper()
	encoders, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output()
	if err != nil || !bytes.Contains(encoders, []byte(" libx264 ")) {
		t.Skip("requires FFmpeg with libx264")
	}
	path := filepath.Join(t.TempDir(), "sample.mp4")
	args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=24000/1001"}
	if audio {
		args = append(args, "-f", "lavfi", "-i", "anullsrc=sample_rate=44100:channel_layout=stereo", "-c:a", "aac")
	}
	args = append(args, "-t", "20", "-c:v", "libx264", "-g", "96", "-bf", "2", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-b:v", "3M")
	args = append(args, fragmentOptions...)
	if out, err := exec.Command("ffmpeg", append(args, path)...).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	return path
}

func encodeTest(t *testing.T, path string, info QualityInfo, at float64) ([]byte, float64) {
	t.Helper()
	ctx := context.Background()
	origin, err := FrameOrigin(ctx, path, at)
	if err != nil || origin > at || at-origin > .042 {
		t.Fatalf("bad preroll %.6f for %.6f: %v", origin, at, err)
	}
	last := origin
	seq := 0
	var out bytes.Buffer
	err = EncodeStream(ctx, path, info, info.Options[len(info.Options)-1], origin, func(f Fragment, b []byte) error {
		if f.Seq != seq || len(b) != f.Size || seq > 0 && (f.Start != last || f.End <= last || f.End-last > 4.2) {
			return fmt.Errorf("unexpected fragment %+v after %d, %.6f", f, seq, last)
		}
		if seq == 0 && f.Codecs == "" {
			return errors.New("missing init")
		}
		if seq > 0 {
			last = f.End
		}
		seq++
		_, err := out.Write(b)
		return err
	})
	if err != nil || seq < 2 || math.Abs(last-info.Duration) > .1 {
		t.Fatalf("invalid final media time %.6f of %.6f: %v", last, info.Duration, err)
	}
	return out.Bytes(), origin
}

func TestStreamClock(t *testing.T) {
	path := qualitySample(t, true)
	info, err := InspectQuality(context.Background(), path, "x")
	if err != nil || len(info.Options) < 2 {
		t.Fatalf("no qualities: %+v %v", info, err)
	}
	for _, at := range []float64{0, 4, 12.7} {
		t.Run(fmt.Sprint(at), func(t *testing.T) {
			data, origin := encodeTest(t, path, info, at)
			if math.Abs(origin*24000/1001-math.Round(origin*24000/1001)) > .0001 {
				t.Fatal("origin off frame grid")
			}
			if at != 0 {
				return
			}
			// Corrupt the second video tfdt, leaving the sequence and bytes intact.
			first := bytes.Index(data, []byte("tfdt"))
			if first < 0 {
				t.Fatal("no tfdt")
			}
			second := bytes.Index(data[first+4:], []byte("tfdt"))
			if second < 0 {
				t.Fatal("no audio clock")
			}
			tail := data[first+4+second+4:]
			third := bytes.Index(tail, []byte("tfdt"))
			if third < 0 {
				t.Fatal("no second fragment")
			}
			tail[third+15] ^= 1
			err := readFragments(bytes.NewReader(data), 0, info.Duration, func(Fragment, []byte) error { return nil })
			if !errors.Is(err, errFragment) {
				t.Fatalf("accepted overlapping clock: %v", err)
			}
		})
	}
	info.Encoder = "libx264"
	info.AudioBitrate = 256000
	encodeTest(t, path, info, 4.3)
}

func TestPreserveInitialTrackOffset(t *testing.T) {
	sample := qualitySample(t, true)
	path := filepath.Join(t.TempDir(), "late.mp4")
	args := []string{"-v", "error", "-itsoffset", "0.083417", "-i", sample, "-i", sample, "-map", "0:v", "-map", "1:a", "-c", "copy"}
	args = append(args, fragmentOptions...)
	if out, err := exec.Command("ffmpeg", append(args, path)...).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	info, err := InspectQuality(context.Background(), path, "test")
	if err != nil || len(info.Options) < 2 {
		t.Fatalf("inspect: %+v %v", info, err)
	}
	data, _ := encodeTest(t, path, info, 0)
	result := filepath.Join(t.TempDir(), "result.mp4")
	if err := os.WriteFile(result, data, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=start_time", "-of", "json", result).Output()
	var p struct {
		Streams []struct {
			Start string `json:"start_time"`
		}
	}
	if err != nil || json.Unmarshal(out, &p) != nil || len(p.Streams) != 2 {
		t.Fatal("invalid track metadata", err)
	}
	video, _ := strconv.ParseFloat(p.Streams[0].Start, 64)
	audio, _ := strconv.ParseFloat(p.Streams[1].Start, 64)
	if math.Abs(video-audio-.083417) > .001 {
		t.Fatalf("lost A/V offset: %v", p)
	}
}

func TestQualityWithoutAudio(t *testing.T) {
	path := qualitySample(t, false)
	info, err := InspectQuality(context.Background(), path, "test")
	if err != nil || info.Audio || len(info.Options) < 2 {
		t.Fatalf("unexpected audio: %+v %v", info, err)
	}
	encodeTest(t, path, info, 3.71)
}

func TestLiveDisplayRatio(t *testing.T) {
	encoders, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output()
	if err != nil || !bytes.Contains(encoders, []byte(" libx264 ")) {
		t.Skip("requires FFmpeg with libx264")
	}
	path := filepath.Join(t.TempDir(), "wide.mp4")
	args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=size=1920x1040:rate=24000/1001:duration=9", "-vf", "setsar=481/480:max=1000", "-c:v", "libx264", "-preset", "veryfast", "-b:v", "3M", "-g", "96"}
	args = append(args, fragmentOptions...)
	if out, err := exec.Command("ffmpeg", append(args, path)...).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	info, err := InspectQuality(context.Background(), path, "wide")
	if err != nil || len(info.Options) < 2 {
		t.Fatalf("inspect: %+v %v", info, err)
	}
	var selected Quality
	for _, q := range info.Options {
		if q.ID == "2000" {
			selected = q
		}
	}
	if selected.Width != 1280 || selected.Height != 692 {
		t.Fatalf("unexpected output size: %v", selected)
	}
	info.Options = []Quality{selected}
	output, _ := encodeTest(t, path, info, 0)
	result := filepath.Join(t.TempDir(), "output.mp4")
	if err := os.WriteFile(result, output, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=display_aspect_ratio", "-of", "csv=p=0", result).Output()
	var x, y float64
	if _, e := fmt.Sscanf(string(out), "%f:%f", &x, &y); err != nil || e != nil || y <= 0 || math.Abs(x/y-1.85) > .001 {
		t.Fatalf("display aspect ratio: %s, %v", out, err)
	}
}
