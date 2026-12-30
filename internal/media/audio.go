package media

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// IDs are one-based audio ordinals in our MP4, with the source default first.
// Codec and channels describe the source so that e.g. two English mixes
// remain distinguishable even after both have been downmixed for browsers.
type AudioTrack struct {
	ID       int    `json:"id"`
	Language string `json:"language,omitempty"`
	Title    string `json:"title,omitempty"`
	Codec    string `json:"codec"`
	Channels int    `json:"channels"`
}

// Matroska commonly stores each stream length as an HH:MM:SS tag.
func (s mediaStream) seconds() float64 {
	if duration := mediaDuration(s.Duration); duration > 0 {
		return duration
	}
	var h, m int
	var sec float64
	if n, _ := fmt.Sscanf(s.Tags.Duration, "%d:%d:%f", &h, &m, &sec); n == 3 && h >= 0 && h < 24*365 && m >= 0 && m < 60 && sec >= 0 && sec < 60 {
		return float64(h*3600+m*60) + sec
	}
	return 0
}

func (info mediaInfo) videoDuration() float64 {
	if v := info.primary("video"); v != nil {
		if d := v.seconds(); d > 0 {
			return d
		}
	}
	return mediaDuration(info.Format.Duration)
}

func (info mediaInfo) audioStreams() []mediaStream {
	first := info.primary("audio")
	if first == nil {
		return nil
	}
	streams := []mediaStream{*first}
	for _, s := range info.Streams {
		if s.Kind == "audio" && s.Index != first.Index {
			streams = append(streams, s)
		}
	}
	return streams
}

func (s mediaStream) canCopyAAC(length float64, requireAlignment bool) bool {
	if s.Codec != "aac" || s.Profile != "LC" || s.Channels > 2 {
		return false
	}
	start, err := strconv.ParseFloat(s.StartTime, 64)
	return !requireAlignment || err == nil && math.Abs(start) < .025 && length > 0 && math.Abs(s.seconds()-length) < .05
}

func importAudio(info mediaInfo) ([]AudioTrack, []string) {
	streams := info.audioStreams()
	length := info.videoDuration()
	var tracks []AudioTrack
	var args []string
	for i, s := range streams {
		title := strings.TrimSpace(s.Tags.Title)
		if title == "" && s.Tags.Handler != "SoundHandler" {
			title = strings.TrimSpace(s.Tags.Handler)
		}
		if runes := []rune(title); len(runes) > 120 {
			title = string(runes[:120])
		}
		lang := strings.ToLower(strings.TrimSpace(s.Tags.Language))
		if len(lang) > 12 || lang == "und" {
			lang = ""
		}
		tracks = append(tracks, AudioTrack{i + 1, lang, title, s.Codec, s.Channels})
		spec := ":a:" + strconv.Itoa(i)
		disp := "0"
		if i == 0 {
			disp = "default"
		}
		args = append(args, "-map", "0:"+strconv.Itoa(s.Index), "-disposition"+spec, disp)
		if lang != "" {
			args = append(args, "-metadata:s"+spec, "language="+lang)
		}
		if title != "" {
			args = append(args, "-metadata:s"+spec, "handler_name="+title)
		}
		// Keep compatible AAC packets when the track already spans the video.
		if s.canCopyAAC(length, len(streams) > 1) {
			args = append(args, "-c"+spec, "copy")
			continue
		}
		args = append(args, "-c"+spec, "aac", "-ac"+spec, "2", "-ar"+spec, "48000", "-b"+spec, "192k")
		if len(streams) > 1 {
			// Fill initial gaps and short commentary tracks without extending the movie.
			filter := "aresample=48000:async=1:first_pts=0"
			if length > 0 {
				end := strconv.FormatFloat(length, 'f', 6, 64)
				filter += ",apad=whole_dur=" + end + ",atrim=duration=" + end
			}
			args = append(args, "-filter"+spec, filter)
		}
	}
	return tracks, args
}
