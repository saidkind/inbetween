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
	"time"
)

func TestSourceProbeKeepsOnlyRealtimeTiers(t *testing.T) {
	original := profiles(4096, 2160, 22_000_000, "1:1", false)
	info := QualityInfo{Options: original}
	gpu := Transcoder{"h264_amf", "d3d11"}
	cpuScale := Transcoder{"h264_amf", "d3d11-cpu"}
	var seen []int
	err := selectSource(context.Background(), &info, []Transcoder{gpu, cpuScale}, func(enc Transcoder, q Quality) (float64, error) {
		if enc == gpu {
			return 0, errors.New("unsupported hardware filter")
		}
		seen = append(seen, q.Width)
		if q.Width > 1280 {
			return 1.1, nil
		}
		return 1.8, nil
	})
	if err != nil || !slices.Equal(seen, []int{1920, 1280}) || info.Transcoder != cpuScale || info.Options[0] != original[0] || info.Options[1].ID != "2000" || info.Note == "" {
		t.Fatalf("probed %v, selected %+v, %v", seen, info, err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(selectSource(cancelled, &info, nil, nil), context.Canceled) {
		t.Fatal("cached cancellation as unavailable")
	}
}

func TestMain10FilterPaths(t *testing.T) {
	for _, mode := range []Transcoder{{"h264_amf", "d3d11"}, {"h264_amf", "amf"}, {"h264_amf", "d3d11-cpu"}, {"h264_videotoolbox", "vt"}, {"libx264", ""}} {
		info := QualityInfo{SourceCodec: "hevc", BitDepth: 10, Transcoder: mode}
		_, filter, gpu := info.filters(sample720)
		if gpu && !strings.Contains(filter, "format=nv12") || !gpu && mode.Acceleration != "" && !strings.Contains(filter, "format=p010le") {
			t.Fatalf("10-bit SDR conversion %v %s", mode, filter)
		}
		for _, hdr := range []string{"PQ", "HLG"} {
			info.HDR = hdr
			for _, mapper := range []string{"scale", "zscale"} {
				info.toneMap = mapper
				args := strings.Join(streamArgs("movie.mp4", info, sample720, 5.125, 0), " ")
				for _, want := range []string{"-ss 5.125000 -f mov -i movie.mp4 -ss 0", "format=yuv420p", "sidedata=delete:MASTERING_DISPLAY_METADATA", "-color_trc bt709", "-fps_mode passthrough", "-bf 0"} {
					if !strings.Contains(args, want) {
						t.Fatalf("missing %s in %s", want, args)
					}
				}
				if mode.Acceleration != "" && !strings.Contains(args, "hwdownload,format=p010le,") {
					t.Fatal(args)
				}
				if mapper == "scale" && (!strings.Contains(args, "intent=perceptual") || strings.Contains(args, "smpte2084") != (hdr == "PQ")) {
					t.Fatal(args)
				}
				if mapper == "zscale" && (!strings.Contains(args, "t=linear") || !strings.Contains(args, "tonemap=mobius") || strings.Contains(args, "tin=16") != (hdr == "PQ")) {
					t.Fatal(args)
				}
			}
		}
	}
}

func TestHEVC4KRealTimeHDR(t *testing.T) {
	if testing.Short() {
		t.Skip("4K integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	encoders, _ := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-encoders").Output()
	if !bytes.Contains(encoders, []byte(" libx265 ")) {
		t.Skip("requires libx265")
	}
	dir := t.TempDir()
	input, err := makeHEVCSample(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	info, err := InspectQuality(ctx, input, "test")
	if err != nil || info.SourceCodec != "hevc" || info.BitDepth != 10 || info.HDR != "PQ" || len(info.Options) == 0 || info.Options[0].Width != 3840 {
		t.Fatalf("incorrect source metadata: %+v %v", info, err)
	}
	if hdrMapper() == "" {
		if len(info.Options) != 1 || !strings.Contains(info.Reason, "色调映射") {
			t.Fatal(info)
		}
		return
	}
	if len(info.Options) == 1 {
		// A slow test runner must still validate conversion and exact seeking.
		if info.Reason == "" {
			t.Fatal("no reason given for unavailable tiers")
		}
		info.Transcoder = Transcoder{Encoder: "libx264"}
		info.Options = append(info.Options, sample720)
	}
	q := info.Options[len(info.Options)-1]
	if q.Width > 1920 || q.Height > 1080 {
		t.Fatal(q)
	}
	data, _ := encodeTest(t, input, info, 5.26)
	out := filepath.Join(dir, "output.mp4")
	if err = os.WriteFile(out, data, 0600); err != nil {
		t.Fatal(err)
	}
	meta, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=codec_name,pix_fmt,color_transfer,color_space,color_primaries,avg_frame_rate", "-of", "default=nw=1", out).Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"codec_name=h264", "pix_fmt=yuv420p\n", "color_space=bt709", "color_transfer=bt709", "color_primaries=bt709", "avg_frame_rate=24/1"} {
		if !strings.Contains(string(meta), want) {
			t.Fatalf("missing %s in %s", want, meta)
		}
	}
}
