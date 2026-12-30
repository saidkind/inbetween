package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"time"

	"inbetween/internal/httpx"
)

// The bit budget includes audio and the MP4 container. It is independent of
// the transport limit (bytes/s), which also applies to cached fragments.
type Quality struct {
	ID      string `json:"id"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Bitrate int    `json:"bitrate"`
}

type QualityInfo struct {
	OnDemand     bool `json:"onDemand,omitempty"`
	Locked       bool `json:"locked,omitempty"`
	original     *originalInput
	Version      string    `json:"version"`
	Duration     float64   `json:"duration"`
	Codecs       string    `json:"codecs"`
	Options      []Quality `json:"options"`
	Reason       string    `json:"reason,omitempty"`
	Audio        bool      `json:"audio"`
	Transcoder   `json:"-"`
	AudioCount   int    `json:"-"`
	AudioBitrate int    `json:"-"`
	SourceCodec  string `json:"sourceCodec"`
	BitDepth     int    `json:"bitDepth"`
	HDR          string `json:"hdr,omitempty"`
	Note         string `json:"note,omitempty"`
	toneMap      string
}

func profiles(w, h, bps int, sar string, hevc bool) []Quality {
	list := []Quality{{"original", w, h, bps}}
	// Fit the displayed picture into the pixel bounds. Shrink only the
	// longer coded dimension before rounding to legal 4:2:0 sizes.
	widthPx, heightPx := float64(w), float64(h)
	if sar != "" && sar != "0:1" {
		var n, d int
		if _, err := fmt.Sscanf(sar, "%d:%d", &n, &d); err != nil || n <= 0 || d <= 0 {
			return list
		}
		ratio := float64(n) / float64(d)
		widthPx *= min(1.0, ratio)
		heightPx /= max(1.0, ratio)
	}
	for _, tier := range []struct{ kb, w, h int }{{8000, 1920, 1080}, {5000, 1920, 1080}, {3000, 1920, 1080}, {2000, 1280, 720}, {1500, 1280, 720}, {800, 854, 480}} {
		// Retain a compatibility option for browsers without HEVC support.
		if tier.kb*1000 > bps*9/10 && !(hevc && tier.kb == 800) {
			continue
		}
		scale := min(1.0, float64(tier.w)/widthPx, float64(tier.h)/heightPx)
		width, height := 2*int(math.Round(widthPx*scale/2)), 2*int(math.Round(heightPx*scale/2))
		if min(width, height) >= 2 {
			list = append(list, Quality{strconv.Itoa(tier.kb), width, height, tier.kb * 1000})
		}
	}
	return list
}

func InspectQuality(ctx context.Context, path, version string) (QualityInfo, error) {
	index, err := ReadStream(path)
	if err != nil {
		return QualityInfo{}, httpx.InputError("这部影片没有可用的分片索引。")
	}
	var meta struct {
		Streams []struct {
			Codec         string `json:"codec_name"`
			Type          string `json:"codec_type"`
			Width, Height int
			Pixels        string `json:"pix_fmt"`
			Transfer      string `json:"color_transfer"`
			SideData      []struct {
				Profile       int `json:"dv_profile"`
				Compatibility int `json:"dv_bl_signal_compatibility_id"`
			} `json:"side_data_list"`
			FrameRate string `json:"avg_frame_rate"`
			Channels  int    `json:"channels"`
			BPS       string `json:"bit_rate"`
			SAR       string `json:"sample_aspect_ratio"`
		}
	}
	var out bytes.Buffer
	err = runMedia(ctx, "ffprobe", "mov", "无法读取影片轨道。", &out, "-v", "error", "-protocol_whitelist", "file", "-f", "mov", "-show_entries", "stream=codec_type,codec_name,width,height,pix_fmt,color_transfer,bit_rate,sample_aspect_ratio,channels,avg_frame_rate:stream_side_data=dv_profile,dv_bl_signal_compatibility_id", "-of", "json", path)
	if err != nil {
		return QualityInfo{}, err
	}
	if json.Unmarshal(out.Bytes(), &meta) != nil || len(meta.Streams) == 0 || index.Duration() <= 0 {
		return QualityInfo{}, httpx.InputError("影片时长或轨道无效。")
	}
	v := meta.Streams[0]
	if v.Type != "video" || v.Width <= 0 || v.Height <= 0 {
		return QualityInfo{}, httpx.InputError("影片画面尺寸无效。")
	}
	info := QualityInfo{Version: version, Duration: index.Duration(), Codecs: index.Codecs, SourceCodec: v.Codec}
	switch v.Pixels {
	case "yuv420p", "yuvj420p":
		info.BitDepth = 8
	case "yuv420p10le":
		info.BitDepth = 10
	}
	switch v.Transfer {
	case "smpte2084":
		info.HDR = "PQ"
	case "arib-std-b67":
		info.HDR = "HLG"
	}
	var incompatibleDV bool
	for _, side := range v.SideData {
		if side.Profile > 0 && side.Compatibility == 0 {
			incompatibleDV = true
		}
	}
	bps := int(float64(index.Size) * 8 / info.Duration)
	for _, s := range meta.Streams {
		if s.Type == "audio" {
			info.AudioCount++
			info.Audio = true
			if s.Codec == "aac" && s.Channels <= 2 {
				rate, _ := strconv.Atoi(s.BPS)
				if info.AudioCount > 1 {
					bps -= rate
				}
				info.AudioBitrate = max(info.AudioBitrate, rate)
			}
		}
	}
	info.Options = profiles(v.Width, v.Height, bps, v.SAR, v.Codec == "hevc")
	if len(info.Options) > 1 && info.Options[1].Bitrate > bps*9/10 {
		info.Note = "0.8 Mbps 供不支持 H.265 的浏览器播放，流量可能高于原画。"
	}
	var num, den int
	_, _ = fmt.Sscanf(v.FrameRate, "%d/%d", &num, &den)
	switch {
	case incompatibleDV:
		info.Reason = "这部杜比视界影片没有兼容的基础画面，请使用原画播放。"
	case info.BitDepth == 0:
		info.Reason = "实时转码支持 8 位或 10 位 4:2:0 影片，仍可对原画限速。"
	case (v.Codec != "h264" && v.Codec != "hevc") || v.Width > 4096 || v.Height > 2160 || den <= 0 || num < 10*den || num > 60*den:
		info.Reason = "实时转码支持最高 4096 × 2160、10–60 帧的 H.264 和 H.265 影片，仍可对原画限速。"
	case len(info.Options) == 1:
		info.Reason = "原画码率已经很低，无需再次压缩。"
	case info.HDR != "" && hdrMapper() == "":
		info.Reason = "服务器缺少 HDR 转 SDR 的色调映射功能，请更新 FFmpeg 或使用原画。"
	case v.Codec == "hevc" || v.Width > 1920 || v.Height > 1080 || num > 30*den || info.BitDepth == 10 || info.HDR != "":
		if info.HDR != "" {
			info.toneMap = hdrMapper()
		}
		if err := probeSource(ctx, path, &info); err != nil {
			return QualityInfo{}, err
		}
	default:
		info.Transcoder = streamEncoder()
		if info.Encoder == "" {
			info.Reason = "服务器没有可用的实时编码器。"
		}
	}
	if info.Reason != "" {
		info.Options = info.Options[:1]
		info.Note = ""
	}
	return info, nil
}

// Measure the exact live muxer and validate all its fragment clocks. The
// capability probe runs once, on demand, without opening a viewer's movie.
var SoftwareLiveAvailable = sync.OnceValue(func() bool { return probeLiveEncoder("libx264") })
var streamEncoder = sync.OnceValue(func() Transcoder {
	if runtime.GOOS == "windows" {
		if amd := windowsAMF(); amd.Encoder != "" {
			return amd
		}
	}
	for _, name := range []string{"h264_videotoolbox", "h264_nvenc", "h264_qsv", "h264_amf"} {
		if runtime.GOOS == "windows" && (name == "h264_videotoolbox" || name == "h264_amf") {
			continue
		}
		if probeLiveEncoder(name) {
			return Transcoder{Encoder: name}
		}
	}
	if SoftwareLiveAvailable() {
		return Transcoder{Encoder: "libx264"}
	}
	return Transcoder{}
})

func probeLiveEncoder(name string) bool {
	const duration = 30
	// A 30 s sample must finish at least 1.3x faster than playback.
	ctx, cancel := context.WithTimeout(context.Background(), 23*time.Second)
	defer cancel()
	args := []string{"-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=s=1920x1080:r=30:d=30", "-c:v", name}
	args = append(args, liveArgs(name, 2776000)...)
	args = append(args, "-pix_fmt", "yuv420p")
	return encodeFragments(ctx, append(args, liveMux...), 0, duration, checkProbeFragment) == nil
}

func liveArgs(encoder string, bps int) []string {
	opts := []string{"-b:v", strconv.Itoa(bps), "-maxrate", strconv.Itoa(bps * 5 / 4), "-bufsize", strconv.Itoa(bps * 2), "-bf", "0"}
	switch encoder {
	case "h264_amf":
		// IDR frames are required at each forced boundary for independent
		// fragment decoding. Keep -bf 0 for the common presentation clock.
		opts = append(opts, "-usage", "transcoding", "-quality", "balanced", "-rc", "vbr_peak", "-forced_idr", "1")
	case "h264_videotoolbox":
		opts = append(opts, "-allow_sw", "0", "-realtime", "1")
	case "libx264":
		opts = append(opts, "-threads:v", "3", "-preset", "veryfast", "-tune", "zerolatency")
	}
	return opts
}

type Fragment struct {
	Seq    int     `json:"seq"`
	Start  float64 `json:"start"`
	End    float64 `json:"end"`
	Size   int     `json:"size"`
	Codecs string  `json:"codecs,omitempty"`
}

var liveMux = []string{"-force_key_frames", "expr:gte(t,n_forced*4)", "-video_track_timescale", "90000", "-movflags", "+delay_moov+frag_keyframe+default_base_moof", "-f", "mp4", "pipe:1"}

var ErrEncoderBusy = errors.New("all media conversion slots in use")

// Produce one continuous fMP4 run. Publication may block to apply backpressure.
// Output-side trimming is essential: otherwise copied AAC preceding the input
// seek can stretch the first video sample by a whole GOP.
func EncodeStream(ctx context.Context, path string, info QualityInfo, q Quality, start float64, publish func(Fragment, []byte) error) error {
	_, err := encodeRange(ctx, path, info, q, start, 0, publish)
	return err
}

func encodeRange(ctx context.Context, path string, info QualityInfo, q Quality, start, limit float64, publish func(Fragment, []byte) error) (time.Duration, error) {
	if info.OnDemand && q.ID == "original" {
		started := time.Now()
		err := runFragments(ctx, originalArgs(path, info, q, start), start, info.Duration, publish, true)
		return time.Since(started), err
	}
	// Imports and live movies share the service's two heavy encoding slots.
	// A displaced idle job may still be draining its FFmpeg process.
	select {
	case conversionSlots <- struct{}{}:
		defer func() { <-conversionSlots }()
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-time.After(6 * time.Second):
		return 0, ErrEncoderBusy
	}
	started := time.Now()
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 9*time.Second)
		defer cancel()
	}
	args := streamArgs(path, info, q, start, limit)
	end := info.Duration
	if limit > 0 {
		end = min(end, start+limit)
	}
	err := encodeFragments(ctx, args, start, end, publish)
	return time.Since(started), err
}

func streamArgs(path string, info QualityInfo, q Quality, start, limit float64) []string {
	if info.OnDemand {
		return originalArgs(path, info, q, start)
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-protocol_whitelist", "file"}
	input, filter, hardwareFrames := info.filters(q)
	args = append(args, input...)
	args = append(args, "-ss", strconv.FormatFloat(start, 'f', 6, 64), "-f", "mov", "-i", path, "-ss", "0", "-map", "0:v:0", "-map", "0:a?", "-map_chapters", "-1", "-map_metadata", "-1", "-sn", "-dn")
	if limit > 0 && start+limit < info.Duration {
		args = append(args, "-t", strconv.FormatFloat(limit, 'f', 6, 64))
	}
	audio := 0
	if info.Audio {
		audio = info.AudioBitrate
		if audio <= 0 || audio > 192000 {
			audio = 128000
			args = append(args, "-c:a", "aac", "-ac", "2", "-b:a", "128k")
		} else {
			args = append(args, "-c:a", "copy")
		}
	}
	return appendLiveVideo(args, info, q, filter, hardwareFrames, audio)
}
func appendLiveVideo(args []string, info QualityInfo, q Quality, filter string, hardwareFrames bool, audio int) []string {
	args = append(args, "-vf", filter, "-fps_mode", "passthrough", "-c:v", info.Encoder)
	if info.HDR != "" {
		args = append(args, "-color_primaries", "bt709", "-colorspace", "bt709", "-color_trc", "bt709", "-color_range", "tv")
	}
	args = append(args, liveArgs(info.Encoder, q.Bitrate-audio-32000)...)
	if !hardwareFrames {
		args = append(args, "-pix_fmt", "yuv420p")
	}
	return append(args, liveMux...)
}

func encodeFragments(ctx context.Context, args []string, start, duration float64, publish func(Fragment, []byte) error) error {
	return runFragments(ctx, args, start, duration, publish, false)
}
func runFragments(ctx context.Context, args []string, start, duration float64, publish func(Fragment, []byte) error, copying bool) error {
	child, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(child, "ffmpeg", args...)
	var diag diagnostic
	cmd.Stderr = &diag
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	err = readMovieFragments(stdout, start, duration, publish, copying)
	if err != nil {
		stop()
	}
	exit := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if exit != nil && (err == nil || errors.Is(err, io.EOF)) {
		return fmt.Errorf("encode: %w: %s", exit, diag.buf.String())
	}
	return err
}

// FrameOrigin snaps the preroll to a presentation timestamp of the source.
// Starting at an integer second otherwise shifts a 24000/1001 movie by a
// different fraction of a frame each time the encoder is restarted.
func FrameOrigin(ctx context.Context, path string, at float64) (float64, error) {
	if at <= 0 {
		return 0, nil
	}
	var out bytes.Buffer
	interval := strconv.FormatFloat(at, 'f', 6, 64) + "%+#1024"
	err := runMedia(ctx, "ffprobe", "mov", "无法确认原片画面时间。", &out, "-v", "error", "-protocol_whitelist", "file", "-f", "mov", "-select_streams", "v:0", "-read_intervals", interval, "-show_entries", "packet=pts_time", "-of", "json", path)
	if err != nil {
		return 0, err
	}
	var batch struct {
		Packets []struct {
			PTS string `json:"pts_time"`
		}
	}
	if err = json.Unmarshal(out.Bytes(), &batch); err != nil {
		return 0, err
	}
	best := -1.0
	for _, packet := range batch.Packets {
		pts, err := strconv.ParseFloat(packet.PTS, 64)
		if err == nil && pts >= 0 && pts <= at && pts > best {
			best = pts
		}
	}
	if best < 0 && at <= .2 {
		return 0, nil
	}
	if best < 0 || at-best > 2 {
		return 0, errFragment
	}
	return best, nil
}
