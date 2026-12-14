package media

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"inbetween/internal/httpx"
)

// StreamSegment is one playable fragment of the fragmented stream.
type StreamSegment struct {
	Duration float64 `json:"d"`
}

// StreamInfo describes a fragmented rendition: the codec string a MediaSource
// needs, plus the duration of every segment in order.
type StreamInfo struct {
	Codecs   string          `json:"codecs"`
	Segments []StreamSegment `json:"segments"`
}

// Duration is the sum of the segment durations, i.e. the playable length.
func (info StreamInfo) Duration() float64 {
	total := 0.0
	for _, segment := range info.Segments {
		total += segment.Duration
	}
	return total
}

// PrepareStream re-muxes the finished MP4 into fragmented MP4 segments. The
// codecs are copied, so this costs disk time rather than encoding time, and the
// result is what a player needs to buffer far ahead of the playhead.
func PrepareStream(ctx context.Context, dir string) (StreamInfo, error) {
	var info StreamInfo
	out := filepath.Join(dir, "stream")
	if err := os.RemoveAll(out); err != nil {
		return info, err
	}
	if err := os.Mkdir(out, 0o700); err != nil {
		return info, err
	}
	// Keep the playlist and working directory together so init.mp4 resolves
	// to the same file whether FFmpeg uses the playlist path or its working directory.
	const playlist = "index.m3u8"
	err := runMediaInDir(ctx, out, "ffmpeg", "mov", "无法生成流式播放分片，请确认影片文件完整。", nil,
		"-v", "error", "-nostdin", "-y", "-i", filepath.Join("..", "video.mp4"), "-map", "0", "-c", "copy",
		"-f", "hls", "-hls_time", "6", "-hls_playlist_type", "vod", "-hls_list_size", "0",
		"-hls_segment_type", "fmp4", "-hls_fmp4_init_filename", "init.mp4",
		"-hls_segment_filename", "seg%05d.m4s", playlist)
	if err != nil {
		return info, err
	}
	if info.Segments, err = readPlaylist(filepath.Join(out, playlist)); err != nil {
		return info, err
	}
	if len(info.Segments) == 0 {
		return info, httpx.InputError("影片没有可播放的分片。")
	}
	if info.Codecs, err = readCodecs(filepath.Join(out, "init.mp4")); err != nil {
		return info, err
	}
	data, err := json.Marshal(info)
	if err != nil {
		return info, err
	}
	return info, os.WriteFile(filepath.Join(out, "index.json"), data, 0o600)
}

func readPlaylist(path string) ([]StreamSegment, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	segments := []StreamSegment{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		after, ok := strings.CutPrefix(line, "#EXTINF:")
		if !ok {
			continue
		}
		value, _, _ := strings.Cut(after, ",")
		if d, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil && d > 0 {
			segments = append(segments, StreamSegment{Duration: d})
		}
	}
	return segments, scanner.Err()
}

// readCodecs turns the avcC/hvcC record in the init segment into the RFC 6381
// string a MediaSource needs before it accepts the stream.
func readCodecs(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	audio := ""
	if bytes.Contains(data, []byte("mp4a")) {
		audio = ",mp4a.40.2"
	}
	if i := bytes.Index(data, []byte("avcC")); i >= 0 && i+8 < len(data) {
		return fmt.Sprintf("avc1.%02X%02X%02X%s", data[i+5], data[i+6], data[i+7], audio), nil
	}
	if i := bytes.Index(data, []byte("hvcC")); i >= 0 && i+17 < len(data) {
		profile := data[i+5]
		space := []string{"", "A", "B", "C"}[profile>>6]
		tier := "L"
		if profile&0x20 != 0 {
			tier = "H"
		}
		compat := uint32(data[i+6])<<24 | uint32(data[i+7])<<16 | uint32(data[i+8])<<8 | uint32(data[i+9])
		level := data[i+16]
		constraints := ""
		for j := 15; j >= 10; j-- {
			if data[i+j] != 0 || constraints != "" {
				constraints = fmt.Sprintf(".%02X", data[i+j]) + constraints
			}
		}
		return fmt.Sprintf("hvc1.%s%d.%X.%s%d%s%s", space, profile&0x1f, reverseBits(compat), tier, level, constraints, audio), nil
	}
	return "", httpx.InputError("未找到视频编码信息，无法启用流式播放。")
}

func reverseBits(v uint32) uint32 {
	var out uint32
	for i := 0; i < 32; i++ {
		out = out<<1 | (v>>uint(i))&1
	}
	return out
}
