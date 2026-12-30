package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"inbetween/internal/httpx"
	"inbetween/shared/formats"
)

// Keep logs bounded, but inspect diagnostics beyond the first 2 KiB. FFmpeg
// may skip damaged Matroska clusters and still return a successful exit code.
type diagnostic struct {
	buf         bytes.Buffer
	tail        string
	incomplete  bool
	outputError bool
}

func (d *diagnostic) Write(p []byte) (int, error) {
	n := len(p)
	if space := 2048 - d.buf.Len(); space > 0 {
		d.buf.Write(p[:min(space, n)])
	}
	if !d.incomplete {
		text := d.tail + strings.ToLower(string(p))
		// FFmpeg also emits "Error opening output file" for missing
		// filters and encoders. Only a specific I/O failure should stop retries.
		for _, hint := range []string{"no space left on device", "disk full", "disk quota exceeded", "error writing trailer", "error writing header", "error opening output files: no such file or directory", "error writing file", "input/output error", "permission denied", "read-only file system"} {
			if strings.Contains(text, hint) {
				d.outputError = true
				break
			}
		}
		d.incomplete = strings.Contains(text, "invalid as first byte of an ebml number") ||
			strings.Contains(text, "ebml header parsing failed") || strings.Contains(text, "file ended prematurely")
		const overlap = 64
		d.tail = strings.Clone(text[max(0, len(text)-overlap):])
	}
	return n, nil
}

func runMedia(ctx context.Context, tool, demux, message string, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, tool, args...)
	var diag diagnostic
	cmd.Stdout, cmd.Stderr = out, &diag
	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if diag.outputError && err != nil {
		return ErrOutput
	}
	if demux == "matroska" && diag.incomplete {
		log.Printf("%s: %q", tool, diag.buf.String())
		return httpx.InputError(incompleteMedia)
	}
	if err == nil {
		return nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("missing %s: %w", tool, err)
	}
	log.Printf("%s: %v: %q", tool, err, diag.buf.String())
	return httpx.InputError(message)
}

type mediaStream struct {
	Index     int
	Codec     string `json:"codec_name"`
	Kind      string `json:"codec_type"`
	SAR       string `json:"sample_aspect_ratio"`
	Pixels    string `json:"pix_fmt"`
	Duration  string
	StartTime string `json:"start_time"`
	Range     string `json:"color_range"`
	Transfer  string `json:"color_transfer"`
	Tags      struct {
		Language, Title, Duration string
		Handler                   string `json:"handler_name"`
	}
	Profile     string
	Channels    int
	Width       int
	Height      int
	Frames      string `json:"nb_read_frames"`
	Disposition struct {
		Default  int
		Attached int `json:"attached_pic"`
	}
}

type mediaInfo struct {
	Streams []mediaStream
	Format  struct {
		Duration  string
		StartTime string `json:"start_time"`
	}
}

func probe(ctx context.Context, path, demux string, countFrames bool) (mediaInfo, error) {
	if countFrames {
		return probeStreams(ctx, path, demux, "-count_frames")
	}
	return probeStreams(ctx, path, demux)
}
func probeStreams(ctx context.Context, path, demux string, options ...string) (mediaInfo, error) {
	var info mediaInfo
	args := append([]string{"-v", "error", "-protocol_whitelist", "file", "-f", demux}, options...)
	args = append(args, "-show_entries", "stream=index,codec_type,codec_name,pix_fmt,sample_aspect_ratio,color_range,color_transfer,duration,start_time,profile,channels,width,height,nb_read_frames:stream_tags=language,title,handler_name,duration:stream_disposition=default,attached_pic:format=duration,start_time", "-of", "json", path)
	var out bytes.Buffer
	if err := runMedia(ctx, "ffprobe", demux, "无法识别文件内容，请检查格式和文件完整性。", &out, args...); err != nil {
		return info, err
	}
	err := json.Unmarshal(out.Bytes(), &info)
	return info, err
}

func (info mediaInfo) primary(kind string) *mediaStream {
	var best *mediaStream
	for i := range info.Streams {
		s := &info.Streams[i]
		if s.Kind == kind && s.Disposition.Attached == 0 && (best == nil || s.Disposition.Default > best.Disposition.Default) {
			best = s
		}
	}
	return best
}

type FileDetails struct {
	Codec       string `json:"codec"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	AudioTracks int    `json:"audioTracks"`
}

func StoredDetails(ctx context.Context, dir string) (FileDetails, error) {
	file, demux := filepath.Join(dir, "video.mp4"), "mov"
	if _, err := os.Stat(file); os.IsNotExist(err) {
		file, demux = filepath.Join(dir, "video.webm"), "matroska"
	}
	info, err := probe(ctx, file, demux, false)
	if err != nil {
		return FileDetails{}, err
	}
	return info.details()
}

func (info mediaInfo) details() (FileDetails, error) {
	video := info.primary("video")
	if video == nil {
		return FileDetails{}, httpx.InputError("未找到视频轨道。")
	}
	details := FileDetails{Codec: video.Codec, Width: video.Width, Height: video.Height}
	for _, stream := range info.Streams {
		if stream.Kind == "audio" {
			details.AudioTracks++
		}
	}
	return details, nil
}

// Limit simultaneous movie conversions while allowing other users to upload or watch.
var conversionSlots = make(chan struct{}, 2)

// A hardware encoder keeps the CPU free during a long conversion. A driver can
// accept the command and still write an empty file, so a candidate is only
// trusted after a short encode probes back as playable.
type videoEncoder struct {
	name    string
	quality []string
}

func x264Encoder(preset, crf string) videoEncoder {
	return videoEncoder{name: "libx264", quality: []string{"-threads:v", "0", "-preset", preset, "-crf", crf}}
}

var libx264 = x264Encoder("veryfast", "20")

var hardwareEncoders = []videoEncoder{
	{name: "h264_amf", quality: []string{"-rc", "cqp", "-qp_i", "20", "-qp_p", "22", "-quality", "balanced"}},
	{name: "h264_nvenc", quality: []string{"-rc", "vbr", "-cq", "22", "-b:v", "0"}},
	{name: "h264_qsv", quality: []string{"-global_quality", "22", "-preset", "medium"}},
}

func pickEncoder(works func(videoEncoder) bool) videoEncoder {
	for _, candidate := range hardwareEncoders {
		if works(candidate) {
			return candidate
		}
	}
	return libx264
}

var (
	encoderOnce   sync.Once
	chosenEncoder videoEncoder
)

// The GPU is tried for every codec: re-encoding 1080p on the CPU runs at about
// two times realtime, which is hours for a long film. Software encoding stays
// the fallback, and HEVC keeps the quality-first preset there.
func encoderForVideo(ctx context.Context, codec string) videoEncoder {
	encoderOnce.Do(func() {
		chosenEncoder = pickEncoder(func(candidate videoEncoder) bool { return encoderWorks(ctx, candidate) })
		if chosenEncoder.name != libx264.name {
			log.Printf("hardware encoder available: %s", chosenEncoder.name)
		}
	})
	if chosenEncoder.name != libx264.name {
		return chosenEncoder
	}
	if codec == "hevc" {
		return x264Encoder("slow", "16")
	}
	return chosenEncoder
}

func encoderWorks(ctx context.Context, encoder videoEncoder) bool {
	dir, err := os.MkdirTemp("", "encoder-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "probe.mp4")
	args := []string{"-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=s=1280x720:r=10", "-t", "1",
		"-c:v", encoder.name}
	args = append(args, encoder.quality...)
	args = append(args, "-pix_fmt", "yuv420p", "-y", path)
	if err := runMedia(ctx, "ffmpeg", "", "", nil, args...); err != nil {
		return false
	}
	info, err := probe(ctx, path, "mov", false)
	return err == nil && info.primary("video") != nil
}

func PrepareVideoWithProgress(ctx context.Context, dir, filename string, keepHEVC bool, report func(Progress)) error {
	_, err := ImportVideo(ctx, dir, filename, keepHEVC, report)
	return err
}

func ImportVideo(ctx context.Context, dir, filename string, keepHEVC bool, report func(Progress)) ([]AudioTrack, error) {
	demux := formats.Video(filename)
	select {
	case conversionSlots <- struct{}{}:
		defer func() { <-conversionSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	report(Progress{Stage: "probing"})
	source := filepath.Join(dir, "source")
	info, err := probe(ctx, source, demux, false)
	if err != nil {
		return nil, err
	}
	video := info.primary("video")
	if video == nil || video.Width <= 0 || video.Height <= 0 {
		return nil, httpx.InputError("文件中没有可播放的视频轨道。")
	}
	var plans []importPlan
	switch {
	case keepHEVC && video.Codec == "hevc":
		plans = []importPlan{{encoder: "copy", output: []string{"-tag:v", "hvc1"}}}
	case video.Codec == "h264" && video.Pixels == "yuv420p":
		plans = []importPlan{{encoder: "copy"}}
	default:
		plans = importPlans(*video, encoderForVideo(ctx, video.Codec), runtime.GOOS)
	}
	return runImport(ctx, dir, demux, info, plans, report)
}

func runImport(ctx context.Context, dir, demux string, info mediaInfo, plans []importPlan, report func(Progress)) ([]AudioTrack, error) {
	video := info.primary("video")
	tracks, audio := importAudio(info)
	source, dest := filepath.Join(dir, "source"), filepath.Join(dir, "video.mp4")
	state := Progress{Duration: info.videoDuration(), Codec: video.Codec}
	var err error
	for _, plan := range plans {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		args := []string{"-v", "error", "-nostdin", "-y", "-protocol_whitelist", "file", "-f", demux}
		args = append(args, plan.input...)
		args = append(args, "-i", source, "-map", "0:"+strconv.Itoa(video.Index), "-map_chapters", "-1", "-map_metadata", "-1", "-sn", "-dn", "-c:v", plan.encoder)
		args = append(args, plan.output...)
		if plan.accel != "" {
			if err := importProbe(ctx, demux, dir, args, video); err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if errors.Is(err, ErrOutput) {
					return nil, err
				}
				log.Printf("import: %s unavailable for %s, trying next path: %v", plan.accel, video.Codec, err)
				continue
			}
		}
		state.Attempt++
		state.Encoder, state.Acceleration = plan.encoder, plan.accel
		state.Stage = "transcoding"
		if plan.encoder == "copy" {
			state.Stage = "remuxing"
		}
		report(state)
		writer := &progressWriter{info: state, report: report}
		args = append(args, audio...)
		args = append(args, fragmentOptions...)
		args = append(args, dest)
		err = runMedia(ctx, "ffmpeg", demux, "无法将影片封装为可播放的 MP4，请确认文件完整且未加密。", writer, append([]string{"-progress", "pipe:1", "-nostats", "-stats_period", "1"}, args...)...)
		if err == nil {
			final := writer.info
			final.Stage = "verifying"
			report(final)
			err = verifyImport(ctx, dest, video, plan, tracks)
		}
		if err == nil {
			return tracks, nil
		}
		if ctx.Err() != nil || errors.Is(err, ErrOutput) {
			return nil, err
		}
		log.Printf("import %s %s: %v", plan.encoder, plan.accel, err)
	}
	return nil, err
}

type importPlan struct {
	encoder, accel string
	input, output  []string
}

func importPlans(video mediaStream, encoder videoEncoder, platform string) []importPlan {
	var plans []importPlan
	// Restrict the zero-copy path to SDR 4:2:0 surfaces with no padding.
	supported := video.Codec == "av1" || video.Codec == "hevc" || video.Codec == "vp9" || video.Codec == "h264"
	if platform == "windows" && encoder.name == "h264_amf" && supported && video.Width%2 == 0 && video.Height%2 == 0 &&
		(video.Pixels == "yuv420p" || video.Pixels == "yuv420p10le") && video.Transfer != "smpte2084" && video.Transfer != "arib-std-b67" && video.Range != "pc" {
		modes := []string{"d3d11", "amf"}
		if video.Pixels == "yuv420p10le" {
			modes = []string{"d3d11", "d3d11-vpp", "amf"}
		}
		for _, mode := range modes {
			input := append(amdInput(mode), "-xerror")
			if mode == "d3d11-vpp" {
				input = append(input, "-init_hw_device", "amf=vpp@amd", "-filter_hw_device", "vpp")
			}
			if mode == "amf" {
				input = append(input, "-c:v", video.Codec+"_amf")
			} else if video.Codec == "av1" {
				// Force the D3D11-capable decoder instead of the default libdav1d.
				input = append(input, "-c:v", "av1", "-extra_hw_frames", "10")
			}
			out := append([]string{}, encoder.quality...)
			if video.Pixels == "yuv420p10le" {
				filter := "vpp_amf"
				if mode == "d3d11" {
					filter = "scale_d3d11"
				}
				out = append(out, "-vf", fmt.Sprintf("%s=%d:%d:format=nv12", filter, video.Width, video.Height))
			} else {
				out = append(out, "-pix_fmt", "+"+mode)
			}
			plans = append(plans, importPlan{encoder.name, mode, input, out})
		}
		if video.Pixels == "yuv420p10le" {
			// Some drivers cannot convert AMF's 10-bit surfaces to NV12 on the
			// GPU. Keep hardware decoding and encoding, and convert on the CPU.
			input := append(amdInput("d3d11"), "-xerror")
			if video.Codec == "av1" {
				input = append(input, "-c:v", "av1", "-extra_hw_frames", "10")
			}
			out := append([]string{}, encoder.quality...)
			out = append(out, "-vf", fmt.Sprintf("hwdownload,format=p010le,scale=%d:%d,format=nv12", video.Width, video.Height))
			plans = append(plans, importPlan{encoder.name, "d3d11-cpu", input, out})
		}
	}
	cpu := func(e videoEncoder) importPlan {
		out := append([]string{}, e.quality...)
		return importPlan{encoder: e.name, output: append(out, "-vf", "pad=ceil(iw/2)*2:ceil(ih/2)*2", "-pix_fmt", "yuv420p")}
	}
	plans = append(plans, cpu(encoder))
	if encoder.name != libx264.name {
		fallback := libx264
		if video.Codec == "hevc" {
			fallback = x264Encoder("slow", "16")
		}
		plans = append(plans, cpu(fallback))
	}
	return plans
}

func importProbe(ctx context.Context, demux, dir string, args []string, video *mediaStream) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	path := filepath.Join(dir, "gpu-probe.mp4")
	defer os.Remove(path)
	if err := runMedia(ctx, "ffmpeg", demux, "硬件转码测试失败。", nil, append(args, "-frames:v", "12", "-an", path)...); err != nil {
		return err
	}
	out, err := probe(ctx, path, "mov", true)
	v := out.primary("video")
	if err != nil {
		return err
	}
	if validGPUOutput(v, video) {
		if frames, _ := strconv.Atoi(v.Frames); frames > 0 {
			return nil
		}
	}
	return errors.New("试转未生成符合要求的 H.264 画面")
}

func validGPUOutput(out, in *mediaStream) bool {
	return out != nil && out.Codec == "h264" && out.Pixels == "yuv420p" && out.Width == in.Width && out.Height == in.Height
}

func verifyImport(ctx context.Context, path string, in *mediaStream, plan importPlan, tracks []AudioTrack) error {
	output, err := probe(ctx, path, "mov", false)
	if err != nil {
		return err
	}
	if output.primary("video") == nil || mediaDuration(output.Format.Duration) == 0 || plan.accel != "" && !validGPUOutput(output.primary("video"), in) {
		return httpx.InputError("影片没有可播放的画面或时长。")
	}
	n := 0
	for _, s := range output.Streams {
		if s.Kind == "audio" {
			n++
		}
	}
	if n != len(tracks) {
		return httpx.InputError("音轨未完整写入，请检查原片。")
	}
	index, err := ReadStream(path)
	if err == nil && n > 1 {
		err = validateAudio(path, index, n)
	}
	return err
}
