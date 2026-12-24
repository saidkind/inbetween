package media

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// An empty Acceleration uses CPU decode and scale, independently of Encoder.
type Transcoder struct {
	Encoder      string
	Acceleration string
}

func checkProbeFragment(f Fragment, _ []byte) error {
	if f.Seq > 0 && f.End-f.Start > 4.2 {
		return fmt.Errorf("分片 %d 超出关键帧间隔", f.Seq)
	}
	return nil
}

const sampleDuration = 30

var sample720 = Quality{"2000", 1280, 720, 2000000}

// Test an actual compressed input. Loop a short silent pattern by remuxing
// so the CPU used to prepare the sample doesn't affect the measurement.
func makeProbeMovie(ctx context.Context, dir string) (string, error) {
	short := filepath.Join(dir, "pattern.mp4")
	path := filepath.Join(dir, "sample.mp4")
	for _, args := range [][]string{
		{"-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=30:duration=3", "-c:v", "libx264", "-threads:v", "4", "-pix_fmt", "yuv420p", "-g", "60", "-b:v", "8M", "-preset", "ultrafast", short},
		{"-stream_loop", "9", "-i", short, "-map", "0:v:0", "-c", "copy", path},
	} {
		out, err := exec.CommandContext(ctx, "ffmpeg", append([]string{"-v", "error", "-nostdin"}, args...)...).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("生成 H.264 测试片失败，请检查 FFmpeg 和 libx264。%w %s", err, out)
		}
	}
	return path, nil
}

func measureTranscode(ctx context.Context, path string, info QualityInfo, q Quality) (time.Duration, float64, error) {
	var first time.Duration
	started := time.Now()
	err := encodeFragments(ctx, streamArgs(path, info, q, 0, 0), 0, info.Duration, func(f Fragment, b []byte) error {
		if f.Seq == 1 {
			first = time.Since(started)
		}
		return checkProbeFragment(f, b)
	})
	return first, info.Duration / time.Since(started).Seconds(), err
}

func windowsAMF() Transcoder {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	list, err := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-encoders").Output()
	if err != nil || !strings.Contains(string(list), " h264_amf ") {
		return Transcoder{}
	}
	dir, err := os.MkdirTemp("", "inbetween-amf-")
	if err == nil {
		defer os.RemoveAll(dir)
		if path, err := makeProbeMovie(ctx, dir); err == nil {
			for _, mode := range []string{"d3d11", "amf", "d3d11-cpu"} {
				t := Transcoder{Encoder: "h264_amf", Acceleration: mode}
				if _, speed, err := measureTranscode(ctx, path, QualityInfo{Transcoder: t, Duration: sampleDuration}, sample720); err == nil && speed >= 1.3 {
					return t
				}
				if ctx.Err() != nil {
					break
				}
			}
		}
	}
	if probeLiveEncoder("h264_amf") {
		return Transcoder{Encoder: "h264_amf"}
	}
	return Transcoder{}
}

// CheckTranscode uses the same encoder selection and fMP4 validation as a
// playback session, without opening the database or any user media.
func CheckTranscode(w io.Writer) error {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return fmt.Errorf("请将 ffprobe 和 ffmpeg 所在的目录加入 PATH。%w", err)
	}
	fmt.Fprintln(w, "正在检测转码能力，使用 30 秒的 1080p H.264 无声测试片，每次只测一路。")
	dir, err := os.MkdirTemp("", "inbetween-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	path, err := makeProbeMovie(ctx, dir)
	if err != nil {
		return err
	}
	t := streamEncoder()
	if t.Encoder == "" {
		return fmt.Errorf("没有通过实时速度和分片校验的编码器")
	}
	if err = reportTranscode(w, path, QualityInfo{Transcoder: t, Duration: sampleDuration, Options: []Quality{sample720, {"3000", 1920, 1080, 3000000}}}); err != nil {
		return err
	}
	fmt.Fprintln(w, "正在测试 4K H.265 10 位 HDR PQ 转 H.264 SDR…")
	check, stop := context.WithTimeout(context.Background(), 90*time.Second)
	defer stop()
	hevc, err := makeHEVCSample(check, dir)
	if err != nil {
		fmt.Fprintln(w, "跳过 4K 测试，生成测试片需要带 10 位 libx265 的 FFmpeg。", err)
		return nil
	}
	info, err := InspectQuality(check, hevc, "check")
	if err != nil {
		return err
	}
	if info.Reason != "" {
		return fmt.Errorf("4K H.265 自检未通过。%s", info.Reason)
	}
	if info.HDR != "PQ" || info.BitDepth != 10 || info.SourceCodec != "hevc" {
		return fmt.Errorf("4K 测试片格式不正确")
	}
	profiles := info.Options[1:]
	info.Options = nil
	for _, q := range profiles {
		if q.ID == "2000" || q.ID == "3000" {
			info.Options = append(info.Options, q)
		}
	}
	if len(info.Options) == 0 {
		info.Options = profiles[:1]
	}
	return reportTranscode(w, hevc, info)
}

func reportTranscode(w io.Writer, path string, info QualityInfo) error {
	t := info.Transcoder
	mode := "CPU 解码和缩放"
	switch t.Acceleration {
	case "d3d11", "amf", "vt":
		mode = "GPU 解码和缩放"
	case "d3d11-cpu":
		mode = "GPU 解码、CPU 缩放"
	}
	fmt.Fprintf(w, "编码器 %s · %s %s\n", t.Encoder, mode, t.Acceleration)
	for _, q := range info.Options {
		limit, stop := context.WithTimeout(context.Background(), 60*time.Second)
		first, speed, err := measureTranscode(limit, path, info, q)
		stop()
		if err != nil {
			return fmt.Errorf("%dp 转码或分片校验失败。%w", q.Height, err)
		}
		result := "通过"
		if speed < 1.3 {
			result = "低于建议的 1.3×"
		}
		fmt.Fprintf(w, "%dp %g Mbps · 首片 %.2f 秒 · 转码 %.2f× · %s\n", q.Height, float64(q.Bitrate)/1000000, first.Seconds(), speed, result)
	}
	return nil
}

// Generate just one second of Main 10 video, then remux it into an indexed
// sample. Test material is local to the check command and never published.
func makeHEVCSample(ctx context.Context, dir string) (string, error) {
	short := filepath.Join(dir, "main10.mp4")
	path := filepath.Join(dir, "4K.mp4")
	args := []string{"-stream_loop", "11", "-i", short, "-c", "copy", "-bsf:v", "hevc_metadata=colour_primaries=9:transfer_characteristics=16:matrix_coefficients=9", "-tag:v", "hvc1"}
	args = append(args, fragmentOptions...)
	for _, step := range [][]string{
		{"-f", "lavfi", "-i", "testsrc2=size=3840x2160:rate=24:duration=1", "-c:v", "libx265", "-pix_fmt", "yuv420p10le", "-preset", "ultrafast", "-x265-params", "log-level=error:pools=4:frame-threads=2:bframes=0", "-b:v", "16M", "-color_primaries", "bt2020", "-colorspace", "bt2020nc", "-color_trc", "smpte2084", short},
		append(args, path),
	} {
		out, err := exec.CommandContext(ctx, "ffmpeg", append([]string{"-nostdin", "-v", "error"}, step...)...).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("%w %s", err, out)
		}
	}
	return path, nil
}
