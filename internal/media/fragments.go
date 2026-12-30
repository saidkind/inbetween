package media

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
)

var errFragment = errors.New("invalid live MP4 fragment")
var be = binary.BigEndian

// Only accept the 32-bit, movie-fragment-relative boxes emitted by our muxer.
func nextBox(r io.Reader) (string, []byte, error) {
	var header [8]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return "", nil, err
	}
	n := be.Uint32(header[:])
	if n < 8 || n > 32<<20 {
		return "", nil, errFragment
	}
	b := make([]byte, n)
	copy(b, header[:])
	if _, err := io.ReadFull(r, b[8:]); err != nil {
		return "", nil, io.ErrUnexpectedEOF
	}
	return string(b[4:8]), b, nil
}

func eachBox(data []byte, kind string) [][]byte {
	var found [][]byte
	for len(data) >= 8 {
		n := int(be.Uint32(data))
		if n < 8 || n > len(data) {
			return nil
		}
		if string(data[4:8]) == kind {
			found = append(found, data[8:n])
		}
		data = data[n:]
	}
	if len(data) > 0 {
		return nil
	}
	return found
}
func box(data []byte, path ...string) []byte {
	for _, kind := range path {
		parts := eachBox(data, kind)
		if len(parts) != 1 {
			return nil
		}
		data = parts[0]
	}
	return data
}

type trackClock struct{ scale, end, delay, skip uint64 }

func (t trackClock) seconds() float64 {
	return (float64(t.end+t.delay) - float64(t.skip)) / float64(t.scale)
}

// delay_moov preserves an initial video delay or partial AAC packet after
// seeking. MSE implementations need not honor an empty leading edit. Move
// that delay into tfdt, leaving one edit for AAC priming or video reordering.
func (t *trackClock) readEdit(trak []byte, movieScale uint32) error {
	edits := box(trak, "edts", "elst")
	if edits == nil {
		return nil
	}
	if len(edits) < 20 || edits[0] != 0 {
		return errFragment
	}
	switch be.Uint32(edits[4:]) {
	case 1:
		t.skip = uint64(be.Uint32(edits[12:]))
		if t.skip > t.scale/5 {
			return errFragment
		}
	case 2:
		if len(edits) != 32 || be.Uint32(edits[12:]) != 0xffffffff || movieScale == 0 {
			return errFragment
		}
		delay := float64(be.Uint32(edits[8:])) / float64(movieScale)
		if delay > .2 {
			return errFragment
		}
		t.delay = uint64(math.Round(delay * float64(t.scale)))
		t.skip = uint64(be.Uint32(edits[24:]))
		if t.skip > 0 {
			// A copied B-frame stream can have both an empty lead-in and
			// a decode offset. Retain the latter as the only edit. Replace
			// the spare entry with a free box to preserve all byte offsets.
			edts := box(trak, "edts")
			if t.skip > t.scale/5 || len(edts) != 40 {
				return errFragment
			}
			be.PutUint32(edts, 28)
			be.PutUint32(edits[4:], 1)
			copy(edits[8:20], edits[20:32])
			be.PutUint32(edits[20:], 12)
			copy(edits[24:28], "free")
			return nil
		}
		for len(trak) >= 8 {
			if string(trak[4:8]) == "edts" {
				copy(trak[4:8], "free")
				return nil
			}
			n := int(be.Uint32(trak))
			if n < 8 || n > len(trak) {
				return errFragment
			}
			trak = trak[n:]
		}
		return errFragment
	default:
		return errFragment
	}
	return nil
}

func clocks(moov []byte) ([]trackClock, error) {
	var result []trackClock
	mvhd := box(moov, "mvhd")
	if len(mvhd) < 24 {
		return nil, errFragment
	}
	offset := 12
	if mvhd[0] == 1 {
		offset = 20
	}
	movieScale := be.Uint32(mvhd[offset:])
	for _, trak := range eachBox(moov, "trak") {
		mdhd := box(trak, "mdia", "mdhd")
		if len(mdhd) < 24 {
			return nil, errFragment
		}
		pos := 12
		if mdhd[0] == 1 {
			pos = 20
		}
		scale := be.Uint32(mdhd[pos:])
		if scale == 0 {
			return nil, errFragment
		}
		t := trackClock{scale: uint64(scale)}
		if err := t.readEdit(trak, movieScale); err != nil {
			return nil, err
		}
		result = append(result, t)
	}
	if len(result) < 1 {
		return nil, errFragment
	}
	return result, nil
}

// Encoded renditions have no B-frames. Copied streams may have composition
// offsets, which remain untouched for the browser's decoder.
// Compute the actual length, including variable frame durations and AAC tails.
func (t *trackClock) advance(traf []byte, video bool, moofSize, mdatSize int, copying bool) error {
	h, d, r := box(traf, "tfhd"), box(traf, "tfdt"), box(traf, "trun")
	if len(h) < 16 || len(d) < 8 || len(r) < 12 {
		return errFragment
	}
	flags := be.Uint32(h) & 0xffffff
	if flags&0x2003b != 0x20038 || len(h) < 20 {
		return errFragment
	}
	dur, size, sampleFlags := be.Uint32(h[8:]), be.Uint32(h[12:]), be.Uint32(h[16:])
	tick := uint64(be.Uint32(d[4:]))
	if d[0] == 1 {
		if len(d) < 12 {
			return errFragment
		}
		tick = be.Uint64(d[4:])
	}
	if tick != t.end {
		return errFragment
	}
	if t.delay > 0 {
		if d[0] != 1 {
			return errFragment
		}
		be.PutUint64(d[4:], tick+t.delay)
	}
	flags = be.Uint32(r) & 0xffffff
	count := be.Uint32(r[4:])
	offset := int(be.Uint32(r[8:])) - moofSize - 8
	if flags&1 == 0 || offset < 0 || count == 0 || count > 100000 {
		return errFragment
	}
	r = r[12:]
	if flags&4 != 0 {
		if len(r) < 4 {
			return errFragment
		}
		sampleFlags = be.Uint32(r)
		r = r[4:]
	}
	for i := uint32(0); i < count; i++ {
		var shift uint32
		for j, field := range []*uint32{&dur, &size, &sampleFlags, &shift} {
			if flags&(0x100<<j) != 0 {
				if len(r) < 4 {
					return errFragment
				}
				*field = be.Uint32(r)
				r = r[4:]
			}
		}
		if video && i == 0 && sampleFlags&0x10000 != 0 {
			return errFragment
		}
		if dur == 0 || size == 0 || (shift != 0 && !(video && copying)) || uint64(dur) > t.scale/4 {
			return errFragment
		}
		offset += int(size)
		if offset > mdatSize {
			return errFragment
		}
		t.end += uint64(dur)
	}
	if len(r) != 0 {
		return errFragment
	}
	return nil
}

func readFragments(r io.Reader, origin, duration float64, send func(Fragment, []byte) error) error {
	return readMovieFragments(r, origin, duration, send, false)
}
func readMovieFragments(r io.Reader, origin, duration float64, send func(Fragment, []byte) error, copying bool) error {
	var init []byte
	var tracks []trackClock
	for len(tracks) == 0 {
		name, b, err := nextBox(r)
		if err != nil {
			return err
		}
		if name != "ftyp" && name != "moov" || len(init)+len(b) > 2<<20 {
			return errFragment
		}
		init = append(init, b...)
		if name == "moov" {
			tracks, err = clocks(init[len(init)-len(b)+8:])
			if err != nil {
				return err
			}
			codecs, err := readCodecs(b[8:])
			if err != nil {
				return err
			}
			if err = send(Fragment{Codecs: codecs, Size: len(init)}, init); err != nil {
				return err
			}
		}
	}
	pos := origin
	for seq := 1; ; seq++ {
		kind, b, err := nextBox(r)
		if err == io.EOF || kind == "mfra" {
			if seq == 1 || math.Abs(pos-duration) > .35 {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		if err != nil {
			return err
		}
		header := box(b[8:], "mfhd")
		if kind != "moof" || len(header) < 8 || int(be.Uint32(header[4:])) != seq {
			return errFragment
		}
		kind, data, err := nextBox(r)
		if err != nil || kind != "mdat" {
			return errFragment
		}
		seen := map[int]bool{}
		for _, traf := range eachBox(b[8:], "traf") {
			h := box(traf, "tfhd")
			if len(h) < 8 {
				return errFragment
			}
			id := int(be.Uint32(h[4:]))
			if id < 1 || id > len(tracks) || seen[id] {
				return errFragment
			}
			seen[id] = true
			if err := tracks[id-1].advance(traf, id == 1, len(b), len(data)-8, copying); err != nil {
				return err
			}
		}
		end := origin + tracks[0].seconds()
		if copying {
			// The edit compensates for leading decode time in a B-frame GOP.
			end += float64(tracks[0].skip) / float64(tracks[0].scale)
		}
		if !seen[1] || end <= pos || end > duration+.35 {
			return errFragment
		}
		for _, track := range tracks[1:] {
			audioEnd := origin + track.seconds()
			if math.Abs(audioEnd-end) > .2 {
				// An AAC trailer may legitimately continue past the last frame.
				if math.Abs(audioEnd-duration) > .08 || math.Abs(end-duration) > .6 {
					return errFragment
				}
				end = max(end, audioEnd)
			}
		}
		if err = send(Fragment{Seq: seq, Start: pos, End: end, Size: len(b) + len(data)}, append(b, data...)); err != nil {
			return err
		}
		pos = end
	}
}
