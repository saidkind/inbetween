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
	"strconv"
	"strings"
	"sync"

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
		for _, hint := range []string{"no space left on device", "disk full", "disk quota exceeded", "error writing trailer", "error writing header", "error opening output file", "error writing file", "input/output error", "permission denied", "read-only file system"} {
			if strings.Contains(text, hint) {
				d.outputError = true
				break
			}
		}
		d.incomplete = strings.Contains(text, "invalid as first byte of an ebml number") ||
			strings.Contains(text, "ebml header parsing failed") || strings.Contains(text, "file ended prematurely")
		const overlap = len("invalid as first byte of an ebml number") - 1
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
	Index       int
	Codec       string `json:"codec_name"`
	Kind        string `json:"codec_type"`
	Pixels      string `json:"pix_fmt"`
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
	Format  struct{ Duration string }
}

func probe(ctx context.Context, path, demux string, countFrames bool) (mediaInfo, error) {
	var info mediaInfo
	args := []string{"-v", "error", "-protocol_whitelist", "file", "-f", demux}
	if countFrames {
		args = append(args, "-count_frames")
	}
	args = append(args, "-show_entries", "stream=index,codec_type,codec_name,pix_fmt,profile,channels,width,height,nb_read_frames:stream_disposition=default,attached_pic:format=duration", "-of", "json", path)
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
	demux := formats.Video(filename)
	select {
	case conversionSlots <- struct{}{}:
		defer func() { <-conversionSlots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	report(Progress{Stage: "probing"})
	source := filepath.Join(dir, "source")
	info, err := probe(ctx, source, demux, false)
	if err != nil {
		return err
	}
	video := info.primary("video")
	if video == nil || video.Width <= 0 || video.Height <= 0 {
		return httpx.InputError("文件中没有可播放的视频轨道。")
	}

	head := []string{"-v", "error", "-nostdin", "-y", "-protocol_whitelist", "file", "-f", demux, "-i", source,
		"-map", "0:" + strconv.Itoa(video.Index), "-map_chapters", "-1", "-map_metadata", "-1", "-sn", "-dn"}
	tail := []string{}
	if audio := info.primary("audio"); audio != nil {
		tail = append(tail, "-map", "0:"+strconv.Itoa(audio.Index))
		if audio.Codec == "aac" && audio.Profile == "LC" && audio.Channels <= 2 {
			tail = append(tail, "-c:a", "copy")
		} else {
			tail = append(tail, "-c:a", "aac", "-ac", "2", "-ar", "48000", "-b:a", "192k")
		}
	}
	dest := filepath.Join(dir, "video.mp4")
	tail = append(tail, fragmentOptions...)
	tail = append(tail, dest)

	state := Progress{Duration: mediaDuration(info.Format.Duration), Codec: video.Codec}
	mux := func(videoArgs ...string) error {
		state.Attempt++
		state.Encoder = videoArgs[1]
		state.Stage = "transcoding"
		if state.Encoder == "copy" {
			state.Stage = "remuxing"
		}
		report(state)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Only imports have stdout available. Live encoders use that pipe for media.
		writer := &progressWriter{info: state, report: report}
		args := append(append(append([]string{}, head...), videoArgs...), tail...)
		return runMedia(ctx, "ffmpeg", demux, "无法将影片封装为可播放的 MP4，请确认文件完整且未加密。", writer, append([]string{"-progress", "pipe:1", "-nostats", "-stats_period", "1"}, args...)...)
	}
	convert := func(encoder videoEncoder) error {
		args := append([]string{"-c:v", encoder.name}, encoder.quality...)
		return mux(append(args, "-vf", "pad=ceil(iw/2)*2:ceil(ih/2)*2", "-pix_fmt", "yuv420p")...)
	}
	switch {
	case keepHEVC && video.Codec == "hevc":
		err = mux("-c:v", "copy", "-tag:v", "hvc1")
	case video.Codec == "h264" && video.Pixels == "yuv420p":
		err = mux("-c:v", "copy")
	default:
		encoder := encoderForVideo(ctx, video.Codec)
		err = convert(encoder)
		if err != nil && encoder.name != libx264.name && ctx.Err() == nil && !errors.Is(err, ErrOutput) {
			log.Printf("falling back to %s: %v", libx264.name, err)
			err = convert(libx264)
		}
	}
	if err != nil {
		return err
	}
	state.Stage = "verifying"
	report(state)
	output, err := probe(ctx, dest, "mov", false)
	if err != nil {
		return err
	}
	duration, _ := strconv.ParseFloat(output.Format.Duration, 64)
	if output.primary("video") == nil || duration <= 0 {
		return httpx.InputError("影片没有可播放的画面或时长。")
	}
	_, err = ReadStream(dest)
	return err
}
