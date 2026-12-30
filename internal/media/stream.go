package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"inbetween/internal/httpx"
)

// The first mapped track is always video. FFmpeg writes one global sidx per
// track, followed by interleaved moof/mdat pairs starting at video keyframes.
var fragmentOptions = []string{
	"-movflags", "+frag_keyframe+delay_moov+default_base_moof+global_sidx",
	"-min_frag_duration", "2000000",
}

type StreamSegment struct {
	Offset   int64   `json:"offset"`
	Size     int64   `json:"size"`
	Duration float64 `json:"d"`
}

type StreamInfo struct {
	Codecs   string          `json:"codecs"`
	Size     int64           `json:"size"`
	InitSize int64           `json:"initSize"`
	Segments []StreamSegment `json:"segments"`
}

func (info StreamInfo) Duration() float64 {
	var total float64
	for _, segment := range info.Segments {
		total += segment.Duration
	}
	return total
}

var invalidIndex = errors.New("影片缺少有效的单文件分片索引")

// ReadStream reads only the MP4 header and its embedded index. In particular,
// no seek through the media payload or ffprobe process is needed for viewers.
func ReadStream(path string) (StreamInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return StreamInfo{}, err
	}
	defer f.Close()
	return readStream(f)
}

func readStream(f *os.File) (StreamInfo, error) {
	if _, err := f.Seek(0, 0); err != nil {
		return StreamInfo{}, err
	}
	stat, err := f.Stat()
	if err != nil {
		return StreamInfo{}, err
	}
	info := StreamInfo{Size: stat.Size()}
	var pos int64
	var endTime float64
	for {
		var header [8]byte
		if _, err := io.ReadFull(f, header[:]); err != nil {
			return StreamInfo{}, err
		}
		n := int64(binary.BigEndian.Uint32(header[:4]))
		kind := string(header[4:])
		if n < 8 || n > info.Size-pos {
			return StreamInfo{}, invalidIndex
		}
		if kind == "moof" {
			if info.Codecs == "" || len(info.Segments) == 0 || pos != info.Segments[0].Offset {
				return StreamInfo{}, invalidIndex
			}
			// AAC can extend a little past the final video frame.
			last := &info.Segments[len(info.Segments)-1]
			last.Duration += max(0, endTime-info.Duration())
			end := last.Offset + last.Size
			if end < info.Size {
				if _, err := f.ReadAt(header[:], end); err != nil || string(header[4:]) != "mfra" || int64(binary.BigEndian.Uint32(header[:4])) != info.Size-end {
					return StreamInfo{}, invalidIndex
				}
			}
			return info, nil
		}
		// Only handle the small 32-bit metadata boxes produced by our muxer.
		if pos+n > 8<<20 || (kind != "ftyp" && kind != "moov" && kind != "sidx") {
			return StreamInfo{}, invalidIndex
		}
		data := make([]byte, n-8)
		if _, err := io.ReadFull(f, data); err != nil {
			return StreamInfo{}, err
		}
		pos += n
		switch kind {
		case "moov":
			info.Codecs, err = readCodecs(data)
			if err != nil {
				return StreamInfo{}, err
			}
			info.InitSize = pos
		case "sidx":
			segments, duration, err := readIndex(data, pos, info.Size)
			if err != nil {
				return StreamInfo{}, err
			}
			if len(info.Segments) == 0 {
				info.Segments = segments
			}
			endTime = max(endTime, duration)
		}
	}
}

// Each reference describes the complete multiplexed fragment. Do not add
// the audio references a second time. Offsets are relative to the box end.
func readIndex(b []byte, boxEnd, fileSize int64) ([]StreamSegment, float64, error) {
	be := binary.BigEndian
	if len(b) < 24 || b[0] > 1 || be.Uint32(b[8:]) == 0 {
		return nil, 0, invalidIndex
	}
	scale := float64(be.Uint32(b[8:]))
	ticks, skip := uint64(be.Uint32(b[12:])), uint64(be.Uint32(b[16:]))
	p := 20
	if b[0] == 1 {
		if len(b) < 32 {
			return nil, 0, invalidIndex
		}
		ticks, skip = be.Uint64(b[12:]), be.Uint64(b[20:])
		p = 28
	}
	count := int(be.Uint16(b[p+2:]))
	p += 4
	if count == 0 || len(b) != p+count*12 || skip > uint64(fileSize-boxEnd) {
		return nil, 0, invalidIndex
	}
	offset := boxEnd + int64(skip)
	segments := make([]StreamSegment, 0, count)
	var previous float64
	for ; p < len(b); p += 12 {
		size := int64(be.Uint32(b[p:]))
		duration := be.Uint32(b[p+4:])
		// High bit means a nested index, not a byte range containing media.
		if size < 16 || size >= 1<<31 || size > fileSize-offset || duration == 0 {
			return nil, 0, invalidIndex
		}
		ticks += uint64(duration)
		end := float64(ticks) / scale
		if end <= previous {
			return nil, 0, invalidIndex
		}
		segments = append(segments, StreamSegment{Offset: offset, Size: size, Duration: end - previous})
		offset += size
		previous = end
	}
	return segments, previous, nil
}

// readCodecs turns the avcC/hvcC record in the init segment into the RFC 6381
// string a MediaSource needs before it accepts the stream.
func readCodecs(data []byte) (string, error) {
	audio := ""
	if bytes.Contains(data, []byte("mp4a")) {
		audio = ",mp4a.40.2"
	}
	if i := bytes.Index(data, []byte("av1C")); i >= 0 && i+8 <= len(data) {
		profile, level := data[i+5]>>5, data[i+5]&31
		tier, depth := "M", 8
		if data[i+6]&128 != 0 {
			tier = "H"
		}
		if data[i+6]&64 != 0 {
			depth = 10
		}
		if data[i+6]&32 != 0 {
			depth = 12
		}
		return fmt.Sprintf("av01.%d.%02d%s.%02d%s", profile, level, tier, depth, audio), nil
	}
	if i := bytes.Index(data, []byte("vpcC")); i >= 0 && i+11 <= len(data) {
		return fmt.Sprintf("vp09.%02d.%02d.%02d%s", data[i+8], data[i+9], data[i+10]>>4, audio), nil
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
