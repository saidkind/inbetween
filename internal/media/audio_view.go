package media

import (
	"bytes"
	"io"
	"os"
	"sort"
)

// An AudioView is a seekable, single-audio MP4. The muxer writes one run
// per track, relative to its moof. Keep only small rewritten headers in RAM.
// Video and AAC packets are read verbatim from the same file for every viewer.
type AudioView struct {
	StreamInfo
	spans []audioSpan
}
type audioSpan struct {
	end, source int64
	header      []byte
}

func (v *AudioView) add(data []byte, off, n int64) {
	if n == 0 {
		return
	}
	v.Size += n
	v.spans = append(v.spans, audioSpan{v.Size, off, data})
}
func (v *AudioView) header(b []byte) { v.add(b, 0, int64(len(b))) }
func (v *AudioView) Memory() int64 {
	n := int64(cap(v.spans))*48 + int64(cap(v.Segments))*24
	for _, s := range v.spans {
		n += int64(cap(s.header))
	}
	return n
}

type audioReader struct {
	*AudioView
	file io.ReaderAt
}

func (v *AudioView) Reader(file io.ReaderAt) io.ReadSeeker {
	return io.NewSectionReader(audioReader{v, file}, 0, v.Size)
}
func (r audioReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errFragment
	}
	i := sort.Search(len(r.spans), func(i int) bool { return r.spans[i].end > off })
	total := 0
	for len(p) > 0 {
		if i >= len(r.spans) {
			return total, io.EOF
		}
		s := r.spans[i]
		start := int64(0)
		if i > 0 {
			start = r.spans[i-1].end
		}
		at := off - start
		n := int(min(int64(len(p)), s.end-off))
		if s.header != nil {
			copy(p[:n], s.header[at:at+int64(n)])
		} else {
			count, err := r.file.ReadAt(p[:n], s.source+at)
			if err != nil {
				return total + count, err
			}
		}
		off += int64(n)
		total += n
		p = p[n:]
		i++
	}
	return total, nil
}

// Only the muxer's 32-bit boxes are accepted. Omitted tracks must disappear
// from both the track list and fragment defaults (trex).
func mp4Box(kind string, data []byte) []byte {
	b := make([]byte, len(data)+8)
	be.PutUint32(b, uint32(len(b)))
	copy(b[4:8], kind)
	copy(b[8:], data)
	return b
}
func audioInit(init []byte, id int) ([]byte, error) {
	moov := box(init, "moov")
	ftyp := box(init, "ftyp")
	tracks := eachBox(moov, "trak")
	defaults := eachBox(box(moov, "mvex"), "trex")
	mvhd := box(moov, "mvhd")
	if id < 1 || id >= len(tracks) || len(defaults) != len(tracks) || mvhd == nil || ftyp == nil {
		return nil, errFragment
	}
	movie := mp4Box("mvhd", mvhd)
	var mvex []byte
	for _, i := range []int{0, id} {
		t := bytes.Clone(tracks[i])
		h := box(t, "tkhd")
		if len(h) < 24 || len(defaults[i]) < 8 {
			return nil, errFragment
		}
		pos := 12
		if h[0] == 1 {
			pos = 20
		}
		if int(be.Uint32(h[pos:])) != i+1 || int(be.Uint32(defaults[i][4:])) != i+1 {
			return nil, errFragment
		}
		h[3] |= 1
		movie = append(movie, mp4Box("trak", t)...)
		mvex = append(mvex, mp4Box("trex", defaults[i])...)
	}
	movie = append(movie, mp4Box("mvex", mvex)...)
	return append(mp4Box("ftyp", ftyp), mp4Box("moov", movie)...), nil
}

type audioRun struct {
	traf       []byte
	start, end int64
}

func fragmentRuns(r io.ReaderAt, seg StreamSegment) ([]byte, map[int]audioRun, error) {
	var h [8]byte
	if _, err := r.ReadAt(h[:], seg.Offset); err != nil {
		return nil, nil, err
	}
	size := int64(be.Uint32(h[:]))
	if string(h[4:]) != "moof" || size < 16 || size > 8<<20 || size+8 >= seg.Size {
		return nil, nil, errFragment
	}
	b := make([]byte, size)
	if _, err := r.ReadAt(b, seg.Offset+8); err != nil {
		return nil, nil, err
	}
	if string(b[size-4:]) != "mdat" || int64(be.Uint32(b[size-8:])) != seg.Size-size {
		return nil, nil, errFragment
	}
	moof := b[:size-8]
	mfhd := box(moof, "mfhd")
	runs := map[int]audioRun{}
	trafs := eachBox(moof, "traf")
	end := seg.Size
	for i := len(trafs) - 1; i >= 0; i-- {
		t := trafs[i]
		h, r := box(t, "tfhd"), box(t, "trun")
		if len(h) < 8 || len(r) < 12 || be.Uint32(h)&0x20001 != 0x20000 || be.Uint32(r)&1 == 0 {
			return nil, nil, errFragment
		}
		id, start := int(be.Uint32(h[4:])), int64(be.Uint32(r[8:]))
		if id < 1 || runs[id].traf != nil || start < size+8 || start >= end {
			return nil, nil, errFragment
		}
		runs[id] = audioRun{t, start, end}
		end = start
	}
	if len(mfhd) != 8 || runs[1].start != size+8 {
		return nil, nil, errFragment
	}
	return mfhd, runs, nil
}

func (v *AudioView) fragment(r io.ReaderAt, seg StreamSegment, id int) error {
	mfhd, runs, err := fragmentRuns(r, seg)
	if err != nil {
		return err
	}
	header := mp4Box("mfhd", mfhd)
	tracks := []audioRun{runs[1]}
	if a, ok := runs[id+1]; ok {
		tracks = append(tracks, a)
	}
	offset := int64(16 + len(header))
	for _, t := range tracks {
		offset += 8 + int64(len(t.traf))
	}
	payload := int64(0)
	for _, t := range tracks {
		be.PutUint32(box(t.traf, "trun")[8:], uint32(offset+payload))
		header = append(header, mp4Box("traf", t.traf)...)
		payload += t.end - t.start
	}
	mdat := mp4Box("mdat", nil)
	be.PutUint32(mdat, uint32(payload+8))
	v.header(append(mp4Box("moof", header), mdat...))
	for _, t := range tracks {
		v.add(nil, seg.Offset+t.start, t.end-t.start)
	}
	return nil
}

// Live renditions share one encode/cache across rooms and audio choices.
func AudioPart(data []byte, seq, id int) (*AudioView, error) {
	v := &AudioView{}
	if seq == 0 {
		init, err := audioInit(data, id)
		if err != nil {
			return nil, err
		}
		v.header(init)
	} else if err := v.fragment(bytes.NewReader(data), StreamSegment{Size: int64(len(data))}, id); err != nil {
		return nil, err
	}
	return v, nil
}

func validateAudio(path string, index StreamInfo, count int) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	init := make([]byte, index.InitSize)
	if _, err = f.ReadAt(init, 0); err != nil {
		return err
	}
	for id := 1; id <= count; id++ {
		if _, err = audioInit(init, id); err != nil {
			return err
		}
	}
	seen := map[int]bool{}
	for _, seg := range index.Segments {
		_, runs, err := fragmentRuns(f, seg)
		if err != nil {
			return err
		}
		for id := range runs {
			seen[id] = true
		}
	}
	for id := 1; id <= count; id++ {
		if !seen[id+1] {
			return errFragment
		}
	}
	return nil
}

func ViewAudio(file *os.File, id int) (*AudioView, error) {
	index, err := readStream(file)
	if err != nil {
		return nil, err
	}
	prefix := make([]byte, index.Segments[0].Offset)
	if _, err = file.ReadAt(prefix, 0); err != nil {
		return nil, err
	}
	init, err := audioInit(prefix[:index.InitSize], id)
	if err != nil {
		return nil, err
	}
	v := &AudioView{}
	v.Codecs = index.Codecs
	v.InitSize = int64(len(init))
	v.header(init)
	// One video sidx describes the entire projected movie. Its first reference
	// begins immediately after the index. The original mfra has obsolete offsets.
	boxes := eachBox(prefix[index.InitSize:], "sidx")
	if len(boxes) == 0 {
		return nil, invalidIndex
	}
	idx := mp4Box("sidx", boxes[0])
	b := idx[8:]
	if b[0] == 1 {
		clear(b[20:28])
		b = b[32:]
	} else {
		clear(b[16:20])
		b = b[24:]
	}
	v.header(idx)
	for i, seg := range index.Segments {
		start := v.Size
		if err := v.fragment(file, seg, id); err != nil {
			return nil, err
		}
		seg.Offset, seg.Size = start, v.Size-start
		be.PutUint32(b[i*12:], uint32(seg.Size))
		v.Segments = append(v.Segments, seg)
	}
	return v, nil
}
