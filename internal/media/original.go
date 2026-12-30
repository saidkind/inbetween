package media

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"inbetween/internal/httpx"
	"inbetween/shared/formats"
)

// Only container metadata is read during upload. In particular, don't let
// avformat_find_stream_info open decoders to fill in missing stream fields.
type OriginalMetadata struct {
	Tracks     []AudioTrack
	DirectType string
	Details    FileDetails
}

func OriginalHeader(ctx context.Context, path, name string) (OriginalMetadata, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var meta OriginalMetadata
	demux := formats.Video(name)
	if demux == "" {
		return meta, httpx.InputError("不支持的原片格式。")
	}
	// FLV and MPEG-PS describe tracks in the packet stream. Let the demuxer
	// identify the container without forcing a format or scanning for tracks.
	// Complete the track list on first selection in a room.
	if demux == "flv" || demux == "mpeg" {
		var format bytes.Buffer
		err := runMedia(ctx, "ffprobe", demux, "无法识别原片格式。", &format,
			"-v", "error", "-protocol_whitelist", "file", "-format_whitelist", demux,
			"-nofind_stream_info", "-show_entries", "format=format_name", "-of", "csv=p=0", path)
		if err != nil {
			return meta, err
		}
		if strings.TrimSpace(format.String()) != demux {
			return meta, httpx.InputError("文件内容与原片格式不符。")
		}
		return meta, nil
	}
	info, err := probeStreams(ctx, path, demux, "-nofind_stream_info")
	if err != nil {
		return meta, err
	}
	if info.primary("video") == nil {
		return meta, httpx.InputError("无法从文件头识别视频轨道，请检查文件或选择「自动 · 优先保留」入库。")
	}
	meta.Details, err = info.details()
	if err != nil {
		return meta, err
	}
	meta.Tracks, _ = importAudio(info)
	// Native playback is safe only when there is no alternative audio to
	// choose and the container has no extra tracks the browser could select.
	if len(meta.Tracks) <= 1 && len(info.Streams) == len(meta.Tracks)+1 {
		v := info.primary("video")
		a := info.primary("audio")
		switch strings.ToLower(filepath.Ext(name)) {
		case ".mp4", ".m4v":
			if (v.Codec == "h264" || v.Codec == "hevc" || v.Codec == "av1") && (a == nil || a.Codec == "aac" && a.Channels <= 2) {
				meta.DirectType = "video/mp4"
			}
		case ".webm":
			if (v.Codec == "vp8" || v.Codec == "vp9" || v.Codec == "av1") && (a == nil || a.Codec == "opus" || a.Codec == "vorbis") {
				meta.DirectType = "video/webm"
			}
		}
	}
	return meta, nil
}

// ResolveOriginal is used only for containers with incomplete track headers.
func ResolveOriginal(ctx context.Context, path, name string) (OriginalMetadata, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var meta OriginalMetadata
	info, err := probe(ctx, path, formats.Video(name), false)
	if err != nil {
		return meta, err
	}
	meta.Details, err = info.details()
	if err == nil {
		meta.Tracks, _ = importAudio(info)
	}
	return meta, err
}

type originalInput struct {
	demux string
	video int
	audio []mediaStream
	start float64
}

// Inspect at first playback, never at upload. No test encode is needed for
// stream copy. Select a real encoder only for a requested H.264 rendition.
func InspectOriginal(ctx context.Context, path, name, version string) (QualityInfo, error) {
	var q QualityInfo
	demux := formats.Video(name)
	if demux == "" {
		return q, httpx.InputError("影片格式不受支持。")
	}
	info, err := probe(ctx, path, demux, false)
	if err != nil {
		return q, err
	}
	v := info.primary("video")
	length := info.videoDuration()
	if v == nil || v.Width < 1 || v.Height < 1 || length <= 0 {
		return q, httpx.InputError("无法确定原片画面尺寸或时长，请使用自动入库。")
	}
	stat, err := os.Stat(path)
	if err != nil {
		return q, err
	}
	input := &originalInput{demux: demux, video: v.Index}
	input.start, _ = strconv.ParseFloat(info.Format.StartTime, 64)
	input.audio = info.audioStreams()
	q = QualityInfo{Version: version, Duration: length, Audio: len(input.audio) > 0, AudioCount: len(input.audio), SourceCodec: v.Codec, OnDemand: true, original: input}
	switch v.Pixels {
	case "yuv420p", "yuvj420p":
		q.BitDepth = 8
	case "yuv420p10le":
		q.BitDepth = 10
	}
	switch v.Transfer {
	case "smpte2084":
		q.HDR = "PQ"
	case "arib-std-b67":
		q.HDR = "HLG"
	}
	bps := max(1, int(float64(stat.Size())*8/length))
	options := profiles(v.Width, v.Height, bps, v.SAR, false)
	switch v.Codec {
	case "h264", "hevc", "av1", "vp9":
		q.Options = append(q.Options, options[0])
	}
	if q.HDR != "" {
		q.toneMap = hdrMapper()
	}
	if q.HDR == "" || q.toneMap != "" {
		// Keep a compatibility rendition even for low bitrate sources with no
		// smaller profiles. Its size and rate do not depend on the network cap.
		compat := profiles(v.Width, v.Height, 10_000_000, v.SAR, false)
		if len(compat) > 1 {
			c := compat[1]
			c.ID = "compatible"
			c.Bitrate = min(c.Bitrate, max(1_500_000, bps))
			q.Options = append(q.Options, c)
			for _, opt := range options[1:] {
				if opt.Bitrate < c.Bitrate {
					q.Options = append(q.Options, opt)
				}
			}
		}
	} else {
		q.Reason = "服务器缺少 HDR 转 SDR 的色调映射功能。"
	}
	if len(q.Options) == 0 {
		return q, httpx.InputError("该原片无法按需播放，请改用自动入库。")
	}
	return q, nil
}

func (q *QualityInfo) SelectEncoder(ctx context.Context, profile string) error {
	if !q.OnDemand {
		return nil
	}
	if profile == "original" {
		q.Transcoder = Transcoder{Encoder: "copy"}
		return nil
	}
	for _, encoder := range sourceTranscoders(ctx) {
		if encoder.Acceleration != "" && (q.BitDepth == 0 || (q.SourceCodec != "av1" && q.SourceCodec != "hevc" && q.SourceCodec != "h264" && q.SourceCodec != "vp9")) {
			continue
		}
		q.Transcoder = encoder
		return nil
	}
	return httpx.InputError("没有可用的 H.264 编码器。")
}

// A copied video must begin at a random-access frame. Use the actual packet
// time for both the FFmpeg input seek and the MediaSource timestamp offset.
func (q QualityInfo) Origin(ctx context.Context, path string, at float64) (float64, error) {
	if !q.OnDemand {
		return FrameOrigin(ctx, path, at)
	}
	if at <= 0 {
		return 0, nil
	}
	if q.Encoder != "copy" {
		return at, nil
	}
	src := q.original
	var out bytes.Buffer
	interval := strconv.FormatFloat(at+src.start, 'f', 6, 64) + "%+#256"
	err := runMedia(ctx, "ffprobe", src.demux, "无法定位原片关键帧。", &out, "-v", "error", "-protocol_whitelist", "file", "-f", src.demux, "-select_streams", strconv.Itoa(src.video), "-read_intervals", interval, "-show_entries", "packet=pts_time,flags", "-of", "json", path)
	if err != nil {
		return 0, err
	}
	var batch struct {
		Packets []struct {
			PTS   string `json:"pts_time"`
			Flags string
		}
	}
	if err = json.Unmarshal(out.Bytes(), &batch); err != nil {
		return 0, err
	}
	for _, pkt := range batch.Packets {
		if !strings.Contains(pkt.Flags, "K") {
			continue
		}
		stamp, err := strconv.ParseFloat(pkt.PTS, 64)
		if err == nil && stamp-src.start <= at+.001 && stamp-src.start >= at-60 {
			return max(0, stamp-src.start), nil
		}
	}
	if at < 15 {
		return 0, nil
	}
	return 0, errFragment
}

func originalArgs(path string, info QualityInfo, q Quality, start float64) []string {
	src := info.original
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-protocol_whitelist", "file"}
	copying := q.ID == "original"
	input, filter, hardware := info.filters(q)
	if !copying {
		args = append(args, input...)
		if info.SourceCodec == "av1" && strings.HasPrefix(info.Acceleration, "d3d11") {
			args = append(args, "-c:v", "av1", "-extra_hw_frames", "10")
		}
	}
	if start > 0 {
		// FFmpeg may seek a few frames before the requested timestamp to
		// reconstruct DTS for Matroska B-frames. At an exact cue this can
		// copy the entire previous GOP. Seek just inside the GOP and undo
		// the offset, retaining audio preroll for aresample's first_pts.
		if copying && src.demux == "matroska" {
			startInside := start + .15
			args = append(args, "-noaccurate_seek", "-itsoffset", "0.15", "-ss", strconv.FormatFloat(startInside, 'f', 6, 64))
		} else {
			args = append(args, "-ss", strconv.FormatFloat(start, 'f', 6, 64))
		}
	}
	args = append(args, "-f", src.demux, "-i", path, "-map", "0:"+strconv.Itoa(src.video), "-map_metadata", "-1", "-map_chapters", "-1", "-sn", "-dn")
	for _, track := range src.audio {
		args = append(args, "-map", "0:"+strconv.Itoa(track.Index))
	}
	audio := 0
	if info.Audio {
		audio = 128000
		if copying {
			audio = 192000
		}
		length := strconv.FormatFloat(info.Duration-start, 'f', 6, 64)
		for i, track := range src.audio {
			spec := ":a:" + strconv.Itoa(i)
			// Seeking can include audio preroll before the selected keyframe.
			// Keep aligned AAC packets intact when remuxing from the start.
			if copying && start == 0 && track.canCopyAAC(info.Duration, true) {
				args = append(args, "-c"+spec, "copy")
				continue
			}
			args = append(args, "-c"+spec, "aac", "-ac"+spec, "2", "-ar"+spec, "48000", "-b"+spec, strconv.Itoa(audio),
				"-filter"+spec, "aresample=48000:async=1:first_pts=0,apad=whole_dur="+length+",atrim=duration="+length)
		}
	}
	if copying {
		args = append(args, "-c:v", "copy")
		if info.SourceCodec == "hevc" {
			args = append(args, "-tag:v", "hvc1")
		}
		return append(args, "-movflags", "+delay_moov+frag_keyframe+default_base_moof", "-min_frag_duration", "1000000", "-f", "mp4", "pipe:1")
	}
	return appendLiveVideo(args, info, q, filter, hardware, audio)
}
