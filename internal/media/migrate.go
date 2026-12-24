package media

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
)

// MigrateVideo runs before the first HTTP range can be served. A playback
// session must never read ranges from two different layouts of the same URL.
func MigrateVideo(ctx context.Context, dir string) error {
	path := filepath.Join(dir, "video.mp4")
	tmp := filepath.Join(dir, ".migrating.mp4")
	// A previous attempt may have stopped before or just after the rename.
	if _, err := ReadStream(path); err == nil {
		return nil
	}
	defer os.Remove(tmp)
	args := []string{"-v", "error", "-nostdin", "-xerror", "-y", "-protocol_whitelist", "file", "-f", "mov", "-i", path, "-map", "0", "-c", "copy"}
	args = append(args, fragmentOptions...)
	args = append(args, tmp)
	// Hash the encoded packets in input order, independently for each track.
	// This second FFmpeg output shares the demux pass with the remux.
	args = append(args, "-map", "0", "-c", "copy", "-f", "streamhash", "-hash", "sha256", "pipe:1")
	var before, after bytes.Buffer
	if err := runMedia(ctx, "ffmpeg", "mov", "旧影片重新封装失败。", &before, args...); err != nil {
		return err
	}
	if _, err := ReadStream(tmp); err != nil {
		return err
	}
	if err := runMedia(ctx, "ffmpeg", "mov", "无法校验重新封装的影片。", &after,
		"-v", "error", "-nostdin", "-xerror", "-protocol_whitelist", "file", "-f", "mov", "-i", tmp,
		"-map", "0", "-c", "copy", "-f", "streamhash", "-hash", "sha256", "pipe:1"); err != nil {
		return err
	}
	if before.Len() == 0 || !bytes.Equal(before.Bytes(), after.Bytes()) {
		return errors.New("重新封装后音视频数据不一致")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
