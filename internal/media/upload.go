package media

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"

	"inbetween/internal/httpx"
	"inbetween/shared/formats"
)

const (
	maxSubtitle = 16 << 20
	MaxPGSBytes = 128 << 20
)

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
		return httpx.InputError("文件为空，请重新选择。")
	}
	return closeErr
}

const incompleteMedia = "电影文件缺少或损坏了部分数据。请等待下载或复制完成后，重新选择电影文件。"

// SaveMovie stores one uploaded movie file. The size limit comes from the
// administrator's setting, so callers pass it in.
func SaveMovie(path, name string, src io.Reader, limit int64) error {
	demux := formats.Video(name)
	if demux == "" {
		return httpx.InputError("不支持此电影格式，请查看上传区的格式列表。")
	}
	if demux == "matroska" {
		r := bufio.NewReader(src)
		header, err := r.Peek(12)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(header) > 0 && len(bytes.Trim(header, "\x00")) == 0 {
			return httpx.InputError(incompleteMedia)
		}
		src = r
	}
	return copyUpload(path, src, limit)
}
