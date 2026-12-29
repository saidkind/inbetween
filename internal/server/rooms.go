package server

import (
	"database/sql"
	"math"
	"sort"
	"sync"
	"time"

	"inbetween/internal/httpx"
	"inbetween/internal/voice"
)

type screenings struct {
	pool *qualityPool
	db   *sql.DB
	library
	mu       sync.Mutex
	rooms    map[string]*room
	chatMu   sync.Mutex
	chatHits map[string][]time.Time
}

type room struct {
	id, name  string
	createdAt time.Time
	voice     voice.Call
	movie     movie
	mu        sync.Mutex
	deleted   bool
	playback
	saveTimer   *time.Timer
	viewers     map[chan struct{}]string
	connections map[string]*participant
	watch       watchSession
	chatSubs    map[chan chatEvent]struct{}
}

type roomPresence struct {
	Viewers     int      `json:"viewers"` // Number of connected pages for older clients.
	ViewerNames []string `json:"viewerNames"`
}

// Call with rm.mu held. Each signed-in username appears once across all its devices.
func (rm *room) presence() roomPresence {
	seen := make(map[string]bool)
	names := make([]string, 0, len(rm.viewers))
	for _, username := range rm.viewers {
		if !seen[username] {
			seen[username] = true
			names = append(names, username)
		}
	}
	sort.Strings(names)
	return roomPresence{Viewers: len(rm.viewers), ViewerNames: names}
}

type snapshot struct {
	Hold       float64   `json:"hold,omitempty"`
	Watch      watchView `json:"watch"`
	Connection string    `json:"connection,omitempty"`
	AudioID    int       `json:"audioId,omitempty"`
	SubtitleID string    `json:"subtitleId"`
	Movie      *movie    `json:"movie"`
	subtitleInfo
	roomPresence
	Playing      bool    `json:"playing"`
	Position     float64 `json:"position"`
	Offset       float64 `json:"offset"`
	Revision     uint64  `json:"revision"`
	SeekRevision uint64  `json:"seekRevision"`
	Resume       bool    `json:"resume"`
}

func (s *screenings) find(id string) (*room, bool) {
	if !validID.MatchString(id) {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rm, ok := s.rooms[id]
	return rm, ok
}

// Call with rm.mu held. Position is measured at the instant of the snapshot.
func (rm *room) state(now time.Time) snapshot {
	position := rm.positionAt(now)
	track := rm.selectedSubtitle()
	var hold float64
	if rm.playing {
		hold = max(0, rm.updated.Sub(now).Seconds())
	}
	return snapshot{AudioID: rm.selectedAudio(), Hold: hold, Movie: rm.currentMovie(), SubtitleID: track.ID, subtitleInfo: subtitleInfo{SubtitleName: track.Name, SubtitleKind: track.Kind}, Playing: rm.playing, Position: position,
		Offset: rm.offset, Revision: rm.revision, SeekRevision: rm.seekRevision, Resume: rm.resume, roomPresence: rm.presence()}
}

func (rm *room) selectedAudio() int {
	if len(rm.movie.AudioTracks) < 2 {
		return 0
	}
	if rm.audioID > 0 && rm.audioID <= len(rm.movie.AudioTracks) {
		return rm.audioID
	}
	return 1
}

func (rm *room) selectedSubtitle() subtitleTrack {
	if track, ok := rm.movie.track(rm.subtitleID); ok {
		return track
	}
	if len(rm.movie.Tracks) > 0 {
		return rm.movie.Tracks[0]
	}
	return subtitleTrack{}
}

func (rm *room) notify() {
	for ch := range rm.viewers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

type command struct {
	AudioID    int      `json:"audioId"`
	Round      uint64   `json:"round,omitempty"`
	Connection string   `json:"connection,omitempty"`
	SubtitleID string   `json:"subtitleId"`
	MovieID    string   `json:"movieId"`
	Action     string   `json:"action"`
	Value      *float64 `json:"value"`
}

func (rm *room) apply(cmd command, now time.Time) error {
	state := rm.state(now)
	switch cmd.Action {
	case "restart", "play":
		if cmd.Action == "restart" {
			if rm.playing || !rm.resume {
				return httpx.Problem{Status: 409, Message: "房间已开始放映或进度已变更。"}
			}
			rm.position = 0
			rm.seekRevision++
		}
		if rm.playing {
			return nil
		}
		rm.updated, rm.playing, rm.resume = now, true, false
	case "pause":
		rm.position, rm.playing = state.Position, false
	case "seek", "offset", "shift", "ended":
		if cmd.Value == nil || math.Abs(*cmd.Value) > 365*24*3600 {
			return httpx.InputError("请输入有效的秒数。")
		}
		v := *cmd.Value
		switch cmd.Action {
		case "seek":
			if v < 0 {
				return httpx.InputError("播放进度不能为负数。")
			}
			rm.position, rm.updated, rm.resume = v, now, false
			rm.seekRevision++
		case "ended":
			// Ignore an ended event if the other viewer has already sought away.
			if !rm.playing || v <= 0 || state.Position < v-0.6 {
				return nil
			}
			rm.position, rm.playing = v, false
		case "shift":
			rm.offset = math.Round((rm.offset+v)*1000) / 1000
		case "offset":
			rm.offset = v
		}
		if cmd.Action == "offset" || cmd.Action == "shift" {
			rm.rememberOffset(state.SubtitleID)
		}
	case "audio":
		if cmd.AudioID < 1 || cmd.AudioID > len(rm.movie.AudioTracks) || len(rm.movie.AudioTracks) < 2 {
			return httpx.InputError("这部影片没有所选的音轨。")
		}
		if cmd.AudioID == state.AudioID {
			return nil
		}
		rm.audioID = cmd.AudioID
	case "subtitle":
		if _, ok := rm.movie.track(cmd.SubtitleID); !ok {
			return httpx.InputError("这部影片没有这份字幕。")
		}
		if cmd.SubtitleID == state.SubtitleID {
			return nil
		}
		rm.rememberOffset(state.SubtitleID)
		rm.subtitleID, rm.offset = cmd.SubtitleID, rm.offsets[cmd.SubtitleID]
	default:
		return httpx.InputError("未知的放映操作。")
	}
	rm.revision++
	return nil
}
