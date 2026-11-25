package media

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"

	"inbetween/internal/httpx"
	"inbetween/shared/formats"
)

var (
	blankLine = regexp.MustCompile(`\n[ \t]*\n(?:[ \t]*\n)*`)
	stamp     = regexp.MustCompile(`^(?:(\d{1,8}):)?([0-5]\d):([0-5]\d)[.,](\d{3})$`)
)

func timestamp(s string) (string, int64, bool) {
	m := stamp.FindStringSubmatch(s)
	if m == nil {
		return "", 0, false
	}
	h, _ := strconv.ParseInt(m[1], 10, 64)
	min, _ := strconv.ParseInt(m[2], 10, 64)
	sec, _ := strconv.ParseInt(m[3], 10, 64)
	ms, _ := strconv.ParseInt(m[4], 10, 64)
	return fmt.Sprintf("%02d:%02d:%02d.%03d", h, min, sec, ms), ((h*60+min)*60+sec)*1000 + ms, true
}

func normalizeSubtitles(raw []byte, isVTT bool) (string, error) {
	if !utf8.Valid(raw) || strings.ContainsRune(string(raw), 0) {
		return "", httpx.InputError("请将字幕保存为 UTF-8 编码后重试。")
	}
	text := strings.TrimPrefix(string(raw), "\uFEFF")
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	blocks := blankLine.Split(strings.TrimSpace(text), -1)
	if isVTT {
		header, _, _ := strings.Cut(blocks[0], "\n")
		if header != "WEBVTT" && !strings.HasPrefix(header, "WEBVTT ") && !strings.HasPrefix(header, "WEBVTT\t") {
			return "", httpx.InputError("VTT 字幕缺少 WEBVTT 文件头。")
		}
		blocks = blocks[1:]
	}

	var out strings.Builder
	out.WriteString("WEBVTT\n\n")
	count := 0
	for _, block := range blocks {
		lines := strings.Split(block, "\n")
		if isVTT && (lines[0] == "NOTE" || strings.HasPrefix(lines[0], "NOTE ") || strings.HasPrefix(lines[0], "NOTE\t")) {
			continue
		}
		if isVTT && (lines[0] == "STYLE" || lines[0] == "REGION") {
			out.WriteString(block + "\n\n")
			continue
		}
		index := 0
		if !strings.Contains(lines[0], "-->") {
			index = 1
		}
		if len(lines) < index+2 {
			return "", httpx.InputError(fmt.Sprintf("第 %d 条字幕缺少时间轴或字幕文本。", count+1))
		}
		left, right, ok := strings.Cut(lines[index], "-->")
		fields := strings.Fields(right)
		if !ok || len(fields) == 0 {
			return "", httpx.InputError(fmt.Sprintf("第 %d 条字幕的时间轴格式有误。", count+1))
		}
		start, a, validStart := timestamp(strings.TrimSpace(left))
		end, b, validEnd := timestamp(fields[0])
		if !validStart || !validEnd || b <= a {
			return "", httpx.InputError(fmt.Sprintf("第 %d 条字幕的起止时间有误。", count+1))
		}
		if index == 1 && isVTT {
			out.WriteString(lines[0] + "\n")
		}
		out.WriteString(start + " --> " + end)
		if isVTT && len(fields) > 1 {
			out.WriteString(" " + strings.Join(fields[1:], " "))
		}
		out.WriteString("\n" + strings.Join(lines[index+1:], "\n") + "\n\n")
		count++
	}
	if count == 0 {
		return "", httpx.InputError("字幕中没有可播放的字幕条目。")
	}
	return out.String(), nil
}

// Subtitles arrive as UTF-8, as UTF-16 with a byte order mark, or as the
// GBK/GB18030 text that Windows editors and Chinese subtitle sites still
// produce. Anything else is refused instead of shown as mojibake.
func decodeSubtitle(raw []byte) (string, error) {
	text, ok := decodeText(raw)
	if !ok {
		return "", httpx.InputError("请将文本字幕保存为 UTF-8、GBK 或带 BOM 的 UTF-16。")
	}
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), nil
}

func decodeText(raw []byte) (string, bool) {
	if text, ok := decodeUTF16(raw); ok {
		return text, true
	}
	if utf8.Valid(raw) && !strings.ContainsRune(string(raw), 0) {
		return strings.TrimPrefix(string(raw), "\uFEFF"), true
	}
	return decodeGB18030(raw)
}

func decodeUTF16(raw []byte) (string, bool) {
	if len(raw) < 2 || len(raw)%2 != 0 {
		return "", false
	}
	var order binary.ByteOrder
	switch string(raw[:2]) {
	case "\xff\xfe":
		order = binary.LittleEndian
	case "\xfe\xff":
		order = binary.BigEndian
	default:
		return "", false
	}
	units := make([]uint16, (len(raw)-2)/2)
	for i := range units {
		units[i] = order.Uint16(raw[2+i*2:])
	}
	return strings.TrimPrefix(string(utf16.Decode(units)), "\uFEFF"), true
}

// GB18030 is a superset of GBK and GB2312, the encodings behind "ANSI" in most
// Chinese subtitle files. The decoder substitutes U+FFFD for bytes it cannot
// map, so a replacement character means this was some other legacy encoding.
func decodeGB18030(raw []byte) (string, bool) {
	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
	if err != nil {
		return "", false
	}
	text := strings.TrimPrefix(string(decoded), "\uFEFF")
	if strings.ContainsRune(text, '\uFFFD') {
		return "", false
	}
	return text, true
}

func SaveSubtitle(ctx context.Context, dir, name string, src io.Reader) error {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	kind := formats.Subtitle(name)
	if kind == "" {
		return httpx.InputError("不支持此字幕格式，请查看上传区的格式列表。")
	}
	if kind == "pgs" {
		path := filepath.Join(dir, "subtitles.sup")
		if err := copyUpload(path, src, MaxPGSBytes); err != nil {
			return err
		}
		info, err := probe(ctx, path, "sup", true)
		if err != nil {
			return err
		}
		stream := info.primary("subtitle")
		if stream != nil && stream.Codec == "hdmv_pgs_subtitle" {
			if frames, _ := strconv.Atoi(stream.Frames); frames > 0 && stream.Width > 0 && stream.Height > 0 {
				return nil
			}
		}
		return httpx.InputError("SUP 中没有可解码的蓝光 PGS 图像字幕。")
	}
	raw, err := io.ReadAll(io.LimitReader(src, maxSubtitle+1))
	if err != nil {
		return err
	}
	if len(raw) > maxSubtitle {
		return httpx.InputError("文本字幕超过 16 MiB，请选择较小的文件。")
	}
	text, err := decodeSubtitle(raw)
	if err != nil {
		return err
	}
	if kind == "ass" {
		script, err := prepareScript(text)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "subtitles.ass"), []byte(script), 0600)
	}
	if ext == "smi" || ext == "sami" {
		path := filepath.Join(dir, "source.smi")
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			return err
		}
		defer os.Remove(path)
		var vtt strings.Builder
		if err := runMedia(ctx, "ffmpeg", "sami", "无法读取 SAMI 字幕。", &vtt, "-v", "error", "-nostdin", "-protocol_whitelist", "file", "-f", "sami", "-i", path, "-f", "webvtt", "pipe:1"); err != nil {
			return err
		}
		text, ext = vtt.String(), "vtt"
	}
	vtt, err := normalizeSubtitles([]byte(text), ext == "vtt")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "subtitles.vtt"), []byte(vtt), 0600)
}
