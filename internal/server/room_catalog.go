package server

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"inbetween/internal/httpx"
)

type roomInfo struct {
	SubtitleID string    `json:"subtitleId,omitempty"`
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	CreatedAt  time.Time `json:"createdAt"`
	Movie      *movie    `json:"movie"`
	roomPresence
	Playing bool `json:"playing"`
}

func (rm *room) currentMovie() *movie {
	if rm.movie.ID == "" {
		return nil
	}
	m := rm.movie
	return &m
}

// The caller holds rm.mu, or owns a new room that has not yet been published.
func (rm *room) info() roomInfo {
	return roomInfo{SubtitleID: rm.selectedSubtitle().ID, ID: rm.id, Name: rm.name, CreatedAt: rm.createdAt, Movie: rm.currentMovie(), roomPresence: rm.presence(), Playing: rm.playing}
}

func (s *screenings) listRooms(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	list := make([]roomInfo, 0, len(s.rooms))
	for _, rm := range s.rooms {
		rm.mu.Lock()
		list = append(list, rm.info())
		rm.mu.Unlock()
	}
	s.mu.Unlock()
	sort.Slice(list, func(i, j int) bool {
		if list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].ID < list[j].ID
		}
		return list[i].CreatedAt.After(list[j].CreatedAt)
	})
	httpx.JSON(w, 200, list)
}

func (s *screenings) detail(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	rm.mu.Lock()
	if rm.deleted {
		rm.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	info := rm.info()
	rm.mu.Unlock()
	httpx.JSON(w, 200, info)
}

func (s *screenings) libraryMovie(id string) (movie, error) {
	if !validID.MatchString(id) {
		return movie{}, httpx.InputError("请选择片库中已有的电影。")
	}
	m, err := readMovie(filepath.Join(s.dir, id))
	if os.IsNotExist(err) {
		return movie{}, httpx.InputError("所选影片已不存在。")
	}
	if err != nil {
		return m, err
	}
	if m.Status == movieFailed {
		return movie{}, httpx.Problem{Status: http.StatusConflict, Message: "这部影片处理失败：" + m.Error}
	}
	if !m.playable() {
		return movie{}, httpx.Problem{Status: http.StatusConflict, Message: "这部影片正在处理中，完成后才能放映。"}
	}
	return m, nil
}

func (s *screenings) createRoom(w http.ResponseWriter, r *http.Request) {
	var form struct {
		Name    string `json:"name"`
		MovieID string `json:"movieId"`
	}
	if !httpx.ReadJSON(w, r, &form, "请检查房间信息。") {
		return
	}
	name := strings.TrimSpace(form.Name)
	if name == "" || utf8.RuneCountInString(name) > 80 {
		httpx.Error(w, 400, "请输入 1 至 80 个字符的房间名。")
		return
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		httpx.Failure(w, err)
		return
	}
	rm := &room{id: hex.EncodeToString(id[:]), name: name, createdAt: time.Now().UTC(), viewers: make(map[chan struct{}]string), chatSubs: make(map[chan chatEvent]struct{})}
	s.mu.Lock()
	if form.MovieID != "" {
		m, err := s.libraryMovie(form.MovieID)
		if err != nil {
			s.mu.Unlock()
			httpx.Failure(w, err)
			return
		}
		rm.movie = m
	}
	_, err := s.db.ExecContext(r.Context(), "INSERT INTO screening_rooms(id,name,movie_id,created_at) VALUES(?,?,?,?)", rm.id, rm.name, rm.movie.ID, rm.createdAt.UnixMilli())
	if err != nil {
		s.mu.Unlock()
		httpx.Failure(w, err)
		return
	}
	info := rm.info()
	s.rooms[rm.id] = rm
	s.mu.Unlock()
	httpx.JSON(w, 201, info)
}

func (s *screenings) selectMovie(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	var form struct {
		MovieID  string `json:"movieId"`
		Previous string `json:"previousMovieId"`
	}
	if !httpx.ReadJSON(w, r, &form, "请检查房间信息。") {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.libraryMovie(form.MovieID)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if rm.deleted {
		http.NotFound(w, r)
		return
	}
	if rm.movie.ID != m.ID {
		if form.Previous != rm.movie.ID {
			httpx.Error(w, 409, "房间里的电影已更换，请重新选择。")
			return
		}
		if _, err = s.db.ExecContext(r.Context(), "UPDATE screening_rooms SET movie_id=?, subtitle_id='' WHERE id=?", m.ID, rm.id); err != nil {
			httpx.Failure(w, err)
			return
		}
		rm.setMovie(m)
	}
	httpx.JSON(w, 200, rm.info())
}

func (rm *room) setMovie(m movie) {
	rm.movie = m
	rm.subtitleID = ""
	rm.position, rm.offset, rm.playing = 0, 0, false
	rm.revision++
	rm.notify()
}
