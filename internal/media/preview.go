package media

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"

	"inbetween/internal/httpx"
	"inbetween/shared/formats"
)

// Keep one preview decoder available while both encoding slots are occupied.
var previewSlots = make(chan struct{}, 2)
var busyPreview = make(chan struct{}, 1)

func PreviewFrame(ctx context.Context, path string, ms int64, quick bool) ([]byte, error) {
	return PreviewSource(ctx, path, filepath.Base(path), ms, quick)
}
func PreviewSource(ctx context.Context, path, name string, ms int64, quick bool) ([]byte, error) {
	demux := formats.Video(name)
	if demux == "" {
		return nil, httpx.InputError("不支持预览此格式。")
	}
	select {
	case previewSlots <- struct{}{}:
		defer func() { <-previewSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if len(conversionSlots) == cap(conversionSlots) {
		select {
		case busyPreview <- struct{}{}:
			defer func() { <-busyPreview }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	data, err := decodePreview(ctx, path, demux, ms, quick)
	// Some films start with audio only. Keep the first visible picture
	// when the requested instant precedes the first video timestamp.
	if err == nil && len(data) == 0 && !quick && ms > 0 && ms < 1000 {
		data, err = decodePreview(ctx, path, demux, 0, true)
	}
	if err == nil && len(data) == 0 {
		return nil, httpx.InputError("这个时间点没有可预览的画面。")
	}
	return data, err
}

func decodePreview(ctx context.Context, path, demux string, ms int64, quick bool) ([]byte, error) {

	// -noaccurate_seek yields the preceding keyframe with timestamps
	// relative to the requested instant. While scrubbing, show it immediately.
	const scale = "scale=384:216:force_original_aspect_ratio=decrease:force_divisible_by=2:out_range=full,format=yuvj420p"
	filter := scale
	if !quick && ms > 0 {
		// The displayed frame is the LAST frame at or before time zero.
		// Reverse only a short run of already scaled frames. This also
		// handles a pointer just past the last video frame in an AAC tail.
		filter = "settb=AVTB,trim=start=-1:end=0.000001," + scale + ",reverse"
	}
	var jpeg bytes.Buffer
	err := runMedia(ctx, "ffmpeg", demux, "暂时无法预览这一帧。", &jpeg,
		"-v", "error", "-nostdin", "-protocol_whitelist", "file", "-threads", "2", "-filter_threads", "1",
		"-ss", fmt.Sprintf("%d.%03d", ms/1000, ms%1000), "-noaccurate_seek", "-f", demux, "-i", path,
		"-map", "0:V:0", "-an", "-sn", "-frames:v", "1", "-vf", filter+",setpts=PTS-STARTPTS",
		"-threads", "1", "-c:v", "mjpeg", "-q:v", "4", "-f", "image2pipe", "pipe:1")
	return jpeg.Bytes(), err
}
