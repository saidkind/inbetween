package media

import (
	"bytes"
	"context"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOriginalCodecs(t *testing.T) {
	for data, want := range map[string]string{
		"av1C\x81\x08\x4c\x00mp4a":         "av01.0.08M.10,mp4a.40.2",
		"av1C\x81\x30\x80\x00":             "av01.1.16H.08",
		"vpcC\x01\x00\x00\x00\x02\x29\xa0": "vp09.02.41.10",
	} {
		if got, err := readCodecs([]byte(data)); err != nil || got != want {
			t.Errorf("got %q, %v, want %q", got, err, want)
		}
	}
}

func TestOriginalAudioAndAMFSelection(t *testing.T) {
	q := QualityInfo{
		OnDemand: true, Duration: 30, SourceCodec: "av1", BitDepth: 10, Audio: true,
		original: &originalInput{demux: "matroska", audio: []mediaStream{
			{Index: 1, Codec: "aac", Profile: "LC", Channels: 2, StartTime: "0", Duration: "30"},
			{Index: 2, Codec: "ac3", Channels: 6},
		}},
	}
	args := strings.Join(originalArgs("original", q, Quality{ID: "original"}, 0), " ")
	for _, flag := range []string{"-c:v copy", "-c:a:0 copy", "-c:a:1 aac"} {
		if !strings.Contains(args, flag) {
			t.Fatal(args)
		}
	}
	q.Transcoder = Transcoder{Encoder: "h264_amf", Acceleration: "d3d11"}
	profile := Quality{ID: "compatible", Width: 1920, Height: 1080, Bitrate: 5000000}
	args = strings.Join(originalArgs("original", q, profile, 20.5), " ")
	for _, flag := range []string{"-hwaccel d3d11va", "-c:v av1", "-ss 20.500000", "scale_d3d11=1920:1080:format=nv12", "-c:v h264_amf"} {
		if !strings.Contains(args, flag) {
			t.Fatal(args)
		}
	}
}

func TestOriginalPlayback(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires FFmpeg")
	}
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "original")
	const name = "test.mkv"
	// Two distinct tracks, with the second marked default, and a long GOP
	// with B-frames to exercise random access and composition offsets.
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=24:d=9",
		"-f", "lavfi", "-i", "sine=f=330:d=9", "-f", "lavfi", "-i", "sine=f=880:d=9", "-map", "0:v", "-map", "1:a", "-map", "2:a",
		"-c:v", "libx264", "-g", "72", "-bf", "3", "-c:a", "ac3", "-ar", "48000", "-metadata:s:a:0", "language=ita", "-metadata:s:a:1", "language=eng",
		"-disposition:a:0", "0", "-disposition:a:1", "default", "-f", "matroska", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	header, err := OriginalHeader(ctx, path, name)
	if err != nil || header.DirectType != "" || len(header.Tracks) != 2 || header.Tracks[0].Language != "eng" || header.Tracks[1].Language != "ita" {
		t.Fatal(header, err)
	}
	info, err := InspectOriginal(ctx, path, name, "v1")
	if err != nil || !info.OnDemand || info.Encoder != "" || info.AudioCount != 2 || len(info.Options) < 2 || info.Options[1].ID != "compatible" {
		t.Fatal(info, err)
	}
	hash := func(src string) string {
		t.Helper()
		out, err := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", src, "-map", "0:v:0", "-c", "copy", "-f", "hash", "-").CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return string(out)
	}
	for _, test := range []struct {
		name   string
		option int
		start  float64
		audio  int
	}{
		{"start", 0, 0, 1}, {"seek", 0, 7.1, 2}, {"compatible", 1, 5.375, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			q := info
			profile := q.Options[test.option]
			if test.option == 0 {
				if err := q.SelectEncoder(ctx, profile.ID); err != nil || q.Encoder != "copy" {
					t.Fatal(q.Encoder, err)
				}
			} else {
				q.Transcoder = Transcoder{Encoder: "libx264"}
			}
			origin, err := q.Origin(ctx, path, test.start)
			if err != nil || origin > test.start || test.start-origin > 3.1 {
				t.Fatal(origin, err)
			}
			var data bytes.Buffer
			end := origin
			err = EncodeStream(ctx, path, q, profile, origin, func(f Fragment, b []byte) error {
				if f.Seq == 0 {
					if !strings.HasPrefix(f.Codecs, "avc1.") || !strings.HasSuffix(f.Codecs, ",mp4a.40.2") {
						t.Fatal(f)
					}
				} else {
					if f.Start != end || f.End <= end {
						t.Fatal(f, end)
					}
					end = f.End
				}
				view, err := AudioPart(b, f.Seq, test.audio)
				if err != nil {
					return err
				}
				_, err = io.Copy(&data, view.Reader(bytes.NewReader(b)))
				return err
			})
			if err != nil || math.Abs(end-q.Duration) > .12 {
				t.Fatal(err, end, q.Duration)
			}
			out := filepath.Join(dir, test.name+".mp4")
			if err = os.WriteFile(out, data.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			if test.start == 0 && hash(path) != hash(out) {
				t.Fatal("video packet contents changed during remux")
			}
			if msg, err := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", out, "-map", "0:v:0", "-map", "0:a:0", "-f", "null", "-").CombinedOutput(); err != nil {
				t.Fatal(err, string(msg))
			}
		})
	}
}
