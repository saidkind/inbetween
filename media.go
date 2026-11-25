package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

//go:embed frontend/src/media-formats.json
var formatJSON []byte
var formats struct {
	Video    map[string]string
	Subtitle map[string]string
}

func init() {
	if err := json.Unmarshal(formatJSON, &formats); err != nil {
		panic(err)
	}
}

func extension(name string) string {
	return strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
}

func copyUpload(path string, src io.Reader, limit int64) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(src, limit+1))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if n > limit {
		return &http.MaxBytesError{Limit: limit}
	}
	if n == 0 {
		return inputError{"文件为空，请重新选择。"}
	}
	return closeErr
}

const incompleteMedia = "电影文件缺少或损坏了部分数据。请等待下载或复制完成后，重新选择电影文件。"

func saveMovie(path, name string, src io.Reader) error {
	demux := formats.Video[extension(name)]
	if demux == "" {
		return inputError{"不支持此电影格式，请查看上传区的格式列表。"}
	}
	if demux == "matroska" {
		r := bufio.NewReader(src)
		header, err := r.Peek(12)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(header) > 0 && len(bytes.Trim(header, "\x00")) == 0 {
			return inputError{incompleteMedia}
		}
		src = r
	}
	return copyUpload(path, src, maxVideo)
}

// Keep logs bounded, but inspect diagnostics beyond the first 2 KiB. FFmpeg
// may skip damaged Matroska clusters and still return a successful exit code.
type diagnostic struct {
	buf        bytes.Buffer
	tail       string
	incomplete bool
}

func (d *diagnostic) Write(p []byte) (int, error) {
	n := len(p)
	if space := 2048 - d.buf.Len(); space > 0 {
		d.buf.Write(p[:min(space, n)])
	}
	if !d.incomplete {
		text := d.tail + strings.ToLower(string(p))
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
	if demux == "matroska" && diag.incomplete {
		log.Printf("%s: %q", tool, diag.buf.String())
		return inputError{incompleteMedia}
	}
	if err == nil {
		return nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("missing %s: %w", tool, err)
	}
	log.Printf("%s: %v: %q", tool, err, diag.buf.String())
	return inputError{message}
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

// Limit simultaneous movie conversions while allowing other users to upload or watch.
var conversionSlots = make(chan struct{}, 2)

func prepareVideo(ctx context.Context, dir, demux string) error {
	select {
	case conversionSlots <- struct{}{}:
		defer func() { <-conversionSlots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	source := filepath.Join(dir, "source")
	info, err := probe(ctx, source, demux, false)
	if err != nil {
		return err
	}
	video := info.primary("video")
	if video == nil || video.Width <= 0 || video.Height <= 0 {
		return inputError{"文件中没有可播放的视频轨道。"}
	}

	args := []string{"-v", "error", "-nostdin", "-protocol_whitelist", "file", "-f", demux, "-i", source,
		"-map", "0:" + strconv.Itoa(video.Index), "-map_chapters", "-1", "-map_metadata", "-1", "-sn", "-dn"}
	if video.Codec == "h264" && video.Pixels == "yuv420p" {
		args = append(args, "-c:v", "copy")
	} else {
		args = append(args, "-c:v", "libx264", "-threads:v", "4", "-preset", "veryfast", "-crf", "20",
			"-vf", "pad=ceil(iw/2)*2:ceil(ih/2)*2", "-pix_fmt", "yuv420p")
	}
	if audio := info.primary("audio"); audio != nil {
		args = append(args, "-map", "0:"+strconv.Itoa(audio.Index))
		if audio.Codec == "aac" && audio.Profile == "LC" && audio.Channels <= 2 {
			args = append(args, "-c:a", "copy")
		} else {
			args = append(args, "-c:a", "aac", "-ac", "2", "-ar", "48000", "-b:a", "192k")
		}
	}
	dest := filepath.Join(dir, "video.mp4")
	args = append(args, "-movflags", "+faststart", dest)
	if err := runMedia(ctx, "ffmpeg", demux, "无法将影片转换为可播放的 MP4，请确认文件完整且未加密。", nil, args...); err != nil {
		return err
	}
	output, err := probe(ctx, dest, "mov", false)
	if err != nil {
		return err
	}
	duration, _ := strconv.ParseFloat(output.Format.Duration, 64)
	if output.primary("video") == nil || duration <= 0 {
		return inputError{"影片没有可播放的画面或时长。"}
	}
	return os.Remove(source)
}
