package media

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAMFImportPlans(t *testing.T) {
	src := mediaStream{Codec: "av1", Width: 1920, Height: 1080, Pixels: "yuv420p10le", Transfer: "bt709"}
	enc := hardwareEncoders[0]
	plans := importPlans(src, enc, "windows")
	if len(plans) != 6 {
		t.Fatalf("plans: %+v", plans)
	}
	for i, mode := range []string{"d3d11", "d3d11-vpp", "amf"} {
		p := plans[i]
		output := strings.Join(p.output, " ")
		input := strings.Join(p.input, " ")
		if p.encoder != "h264_amf" || p.accel != mode || !strings.HasPrefix(output, "-rc cqp -qp_i 20 -qp_p 22 -quality balanced") || strings.Contains(output, "setsar") || strings.Contains(output, "hwdownload") {
			t.Errorf("quality or frame path changed: %+v", p)
		}
		if !strings.Contains(output, "=1920:1080:format=nv12") {
			t.Error(output)
		}
		if i < 2 && (!strings.Contains(input, "-hwaccel d3d11va") || !strings.Contains(input, "-c:v av1 -extra_hw_frames 10")) {
			t.Error(input)
		}
		if i == 0 && !strings.Contains(output, "scale_d3d11=") || i == 1 && !strings.Contains(output, "vpp_amf=") || i == 2 && !strings.Contains(input, "-c:v av1_amf") {
			t.Error(p)
		}
	}
	hybrid := plans[3]
	hybridInput, hybridOutput := strings.Join(hybrid.input, " "), strings.Join(hybrid.output, " ")
	if hybrid.encoder != "h264_amf" || hybrid.accel != "d3d11-cpu" ||
		!strings.HasPrefix(hybridOutput, "-rc cqp -qp_i 20 -qp_p 22 -quality balanced") ||
		!strings.Contains(hybridInput, "-hwaccel d3d11va") || !strings.Contains(hybridInput, "-c:v av1 -extra_hw_frames 10") ||
		!strings.Contains(hybridOutput, "-vf hwdownload,format=p010le,scale=1920:1080,format=nv12") || strings.Contains(hybridOutput, "-pix_fmt") {
		t.Fatalf("hybrid 10-bit path: %+v", hybrid)
	}
	if plans[4].encoder != "h264_amf" || plans[4].accel != "" || !strings.Contains(strings.Join(plans[4].output, " "), "-pix_fmt yuv420p") {
		t.Fatal(plans[4])
	}
	if plans[5].encoder != "libx264" || !strings.Contains(strings.Join(plans[5].output, " "), "-crf 20") {
		t.Fatal(plans[5])
	}
	if p := importPlans(src, enc, "linux"); len(p) != 2 || p[0].accel != "" {
		t.Fatal(p)
	}
	src.Pixels = "yuv420p"
	if p := importPlans(src, enc, "windows"); len(p) != 4 || strings.Contains(strings.Join(p[0].output, " "), "-vf") || p[0].accel != "d3d11" {
		t.Fatal(p)
	}
	for _, video := range []mediaStream{
		{Codec: "av1", Pixels: "yuv420p10le", Transfer: "smpte2084"},
		{Codec: "vp9", Pixels: "yuv420p", Range: "pc"},
		{Codec: "hevc", Pixels: "yuv420p10le", Width: 511},
		{Codec: "av1", Pixels: "yuv444p"},
	} {
		if p := importPlans(video, enc, "windows"); len(p) != 2 || p[0].accel != "" {
			t.Fatal(p)
		}
	}
}

func TestImportRetryAndCancellation(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires FFmpeg")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "source")
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=64x48:r=24:d=1", "-c:v", "mpeg4", "-f", "matroska", src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	ctx := context.Background()
	info, err := probe(ctx, src, "matroska", false)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the retry loop with real FFmpeg processes on hosts without AMD:
	// an unavailable GPU filter, a failed encode and a working software retry.
	plans := []importPlan{
		{encoder: "libx264", accel: "d3d11", output: []string{"-vf", "missing_gpu_scaler"}},
		{encoder: "unavailable_video_encoder"},
		{encoder: "libx264", output: libx264.quality},
	}
	var last Progress
	_, err = runImport(ctx, dir, "matroska", info, plans, func(p Progress) { last = p })
	if err != nil || last.Attempt != 2 || last.Encoder != "libx264" || last.Acceleration != "" || last.Stage != "verifying" {
		t.Fatal(err, last)
	}
	if _, err = os.Stat(filepath.Join(dir, "gpu-probe.mp4")); !os.IsNotExist(err) {
		t.Fatal("temporary probe survived")
	}
	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	calls := 0
	_, err = runImport(cancelled, dir, "matroska", info, plans[1:], func(p Progress) { calls++; cancel() })
	if err != context.Canceled || calls != 1 {
		t.Fatalf("retried a cancelled import: %v, %d", err, calls)
	}
}

func TestAudioCopyRequiresCompatibleMixAndClock(t *testing.T) {
	info := mediaInfo{Streams: []mediaStream{
		{Kind: "video", Duration: "60"},
		{Kind: "audio", Index: 1, Codec: "aac", Profile: "LC", Channels: 2, StartTime: "0", Duration: "60.01"},
		{Kind: "audio", Index: 2, Codec: "aac", Profile: "LC", Channels: 2, StartTime: "1", Duration: "59"},
		{Kind: "audio", Index: 3, Codec: "aac", Profile: "LC", Channels: 6, StartTime: "0", Duration: "60"},
	}}
	_, args := importAudio(info)
	cmd := strings.Join(args, " ")
	for _, want := range []string{"-c:a:0 copy", "-c:a:1 aac", "-c:a:2 aac", "apad=whole_dur=60.000000,atrim=duration=60.000000"} {
		if !strings.Contains(cmd, want) {
			t.Fatal(cmd)
		}
	}
	if strings.Contains(cmd, "-filter:a:0") {
		t.Fatal(cmd)
	}
}

func TestMultiAudioImportAndPlayback(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires FFmpeg")
	}
	ctx := context.Background()
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	// A short commentary, a non-first default, and two mixes in one language.
	cmd := exec.Command("ffmpeg", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24:duration=9",
		"-f", "lavfi", "-i", "sine=frequency=220:duration=3",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=9",
		"-f", "lavfi", "-i", "sine=frequency=880:duration=9",
		"-map", "0:v", "-map", "1:a", "-map", "2:a", "-map", "3:a", "-metadata:s:a:0", "language=ita", "-metadata:s:a:1", "language=eng", "-metadata:s:a:2", "language=eng", "-metadata:s:a:2", "title=Commentary", "-disposition:a:0", "0", "-disposition:a:1", "default", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-g", "48", "-c:a", "ac3", "-f", "matroska", source)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	tracks, err := ImportVideo(ctx, dir, "source.mkv", true, func(p Progress) {
		if p.Stage == "transcoding" {
			t.Error("compatible H.264 must be copied")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 3 || tracks[0].Language != "eng" || tracks[1].Language != "ita" || tracks[2].Title != "Commentary" {
		t.Fatal(tracks)
	}
	path := filepath.Join(dir, "video.mp4")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = ViewAudio(f, 4); err == nil {
		t.Fatal("accepted missing track")
	}
	full, err := ReadStream(path)
	if err != nil || math.Abs(full.Duration()-9) > .1 || len(full.Segments) < 2 {
		t.Fatalf("duration/index %v, %v", full, err)
	}
	check := func(path, stream string) string {
		b, e := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", path, "-map", stream, "-c", "copy", "-f", "hash", "-").CombinedOutput()
		if e != nil {
			t.Fatal(e, string(b))
		}
		return string(b)
	}
	videoHash := check(path, "0:v:0")
	seen := map[string]bool{}
	for i, track := range tracks {
		v, err := ViewAudio(f, track.ID)
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(v.Reader(f))
		if err != nil || len(content) != int(v.Size) || v.Size >= full.Size {
			t.Fatalf("projection size %d, %v", len(content), err)
		}
		for _, s := range v.Segments {
			r := v.Reader(f)
			if _, err := r.Seek(s.Offset-2, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			b := make([]byte, s.Size+2)
			if _, err := io.ReadFull(r, b); err != nil || !bytes.Equal(b, content[s.Offset-2:s.Offset+s.Size]) {
				t.Fatal("range does not match full response", err)
			}
		}
		selected := filepath.Join(dir, fmt.Sprintf("%d.mp4", i))
		if err = os.WriteFile(selected, content, 0600); err != nil {
			t.Fatal(err)
		}
		index, e := ReadStream(selected)
		if e != nil || index.Size != v.Size || len(index.Segments) != len(full.Segments) {
			t.Fatal("invalid rewritten sidx", e)
		}
		info, e := probe(ctx, selected, "mov", false)
		a := info.primary("audio")
		if e != nil || len(info.Streams) != 2 || a == nil || a.Codec != "aac" || a.Channels != 2 || a.Tags.Language != track.Language {
			t.Fatal(info, e)
		}
		hash := check(selected, "0:a:0")
		if seen[hash] || hash != check(path, fmt.Sprintf("0:a:%d", i)) || check(selected, "0:v:0") != videoHash {
			t.Fatalf("track %d packet mismatch", i)
		}
		seen[hash] = true
	}
	info := QualityInfo{Audio: true, AudioCount: 3, Transcoder: Transcoder{Encoder: "libx264"}, Duration: full.Duration()}
	var live [2]bytes.Buffer
	err = EncodeStream(ctx, path, info, Quality{ID: "800", Width: 320, Height: 180, Bitrate: 800000}, 0, func(f Fragment, data []byte) error {
		for i := range live {
			v, err := AudioPart(data, f.Seq, i+1)
			if err != nil {
				return err
			}
			if _, err = io.Copy(&live[i], v.Reader(bytes.NewReader(data))); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var prev string
	for i, b := range live {
		file := filepath.Join(dir, fmt.Sprintf("live-%d.mp4", i))
		if err := os.WriteFile(file, b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", file, "-f", "null", "-").CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		h := check(file, "0:a")
		if h == prev {
			t.Fatal("live tracks identical")
		}
		prev = h
	}
}
