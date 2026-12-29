package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"inbetween/internal/auth"
	"inbetween/internal/media"
)

func TestPlaybackSessionRangeAndOwnership(t *testing.T) {
	s, room := watchRoom(t)
	accounts, err := auth.New(s.db)
	if err != nil {
		t.Fatal(err)
	}
	user := credentials{"viewer", "viewer-password"}
	if _, err := accounts.Bootstrap(user.Username, user.Password); err != nil {
		t.Fatal(err)
	}
	room.connections["a"].name = user.Username
	id := room.movie.ID
	base := "/api/movies/" + id + "/playbacks"
	mux := http.NewServeMux()
	s.registerQuality(mux)
	req := accountRequest(t, accounts.Protect(mux))
	login := accountRequest(t, http.HandlerFunc(accounts.Login))("POST", "/api/auth/login", user, nil, nil)
	checkResponse(t, login, 200)
	cookie := login.Result().Cookies()[0]
	src := filepath.Join(s.dir, id, "video.mp4")
	if err := os.WriteFile(src, []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	stat, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	version := fmt.Sprintf("%x-%x", stat.Size(), stat.ModTime().UnixNano())
	s.pool.info[id] = media.QualityInfo{Version: version, Duration: 500, Options: []media.Quality{{ID: "original"}}}
	play := playbackRequest{Room: id, Connection: "b", Profile: "original", Version: version, Request: "first", Revision: 1, Limit: 500000}
	checkResponse(t, req("POST", base, play, nil, nil), 401)
	checkResponse(t, req("POST", base, play, cookie, nil), 409)
	play.Connection = "a"
	play.Limit = 6
	checkResponse(t, req("POST", base, play, cookie, nil), 400)
	play.Limit = 500000
	play.Profile = "custom"
	checkResponse(t, req("POST", base, play, cookie, nil), 422)
	play.Profile = "original"
	play.Audio = 2
	checkResponse(t, req("POST", base, play, cookie, nil), 409)
	play.Audio = 0
	created := req("POST", base, play, cookie, nil)
	checkResponse(t, created, 201)
	duplicate := req("POST", base, play, cookie, nil)
	checkResponse(t, duplicate, 200)
	if created.Body.String() != duplicate.Body.String() {
		t.Fatal("retry created another playback")
	}
	var result struct{ ID string }
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil || result.ID == "" {
		t.Fatal("missing id")
	}
	url := base + "/" + result.ID
	headers := map[string]string{"Range": "bytes=1-4"}
	res := req("GET", url+"/source", nil, cookie, headers)
	checkResponse(t, res, 206)
	if res.Body.String() != "1234" || res.Header().Get("Content-Range") != "bytes 1-4/10" {
		t.Fatal("invalid original range")
	}
	checkResponse(t, req("GET", url+"/source", nil, cookie, nil), 416)
	checkResponse(t, req("PATCH", url, map[string]int{"limit": 250000, "revision": 4}, cookie, nil), 204)
	checkResponse(t, req("PATCH", url, map[string]int{"limit": 0, "revision": 3}, cookie, nil), 409)
	play.Request = "second"
	play.Revision = 5
	checkResponse(t, req("POST", base, play, cookie, nil), 201)
	play.Request = "third"
	play.Revision++
	checkResponse(t, req("POST", base, play, cookie, nil), 429)
	s.pool.mu.Lock()
	for _, v := range s.pool.sessions {
		if v.budget != s.pool.budgets["a"] || v.job != nil {
			t.Error("range requests must share a single budget and never encode")
		}
	}
	s.pool.mu.Unlock()
	checkResponse(t, req("DELETE", url, nil, cookie, nil), 204)
	checkResponse(t, req("DELETE", url, nil, cookie, nil), 204)
	checkResponse(t, req("GET", url+"/source", nil, cookie, headers), 410)
	s.pool.withdraw("", "a")
	s.pool.disabled = true
	checkResponse(t, req("POST", base, play, cookie, nil), 503)
}

func TestSharedBandwidth(t *testing.T) {
	var b bandwidth
	if !b.set(250000, 1) || b.set(0, 1) {
		t.Fatal("stale limit accepted")
	}
	start := time.Now()
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 3 {
				if err := b.wait(context.Background(), 16000); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if elapsed := time.Since(start); elapsed < 375*time.Millisecond {
		t.Fatalf("two requests exceeded their shared budget: %v", elapsed)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(b.wait(ctx, 2048), context.Canceled) {
		t.Fatal("closed request still sending")
	}
	if !b.set(0, 2) || b.set(250000, 1) {
		t.Fatal("reordered PATCH changed rate")
	}
}

func TestSharedJobAndCache(t *testing.T) {
	p := newQualityPool(t.TempDir())
	if err := os.MkdirAll(p.dir, 0700); err != nil {
		t.Fatal(err)
	}
	profile := media.Quality{ID: "2000"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j := &encodeJob{id: "one", movie: "film", version: "v1", profile: profile, origin: 32, produced: 40, last: 2, parts: map[int]*cacheEntry{}, cancel: cancel, wake: make(chan struct{}, 1)}
	p.jobs[j.id] = j
	for i := 0; i <= 2; i++ {
		name := filepath.Join(p.dir, fmt.Sprint(i)+".part")
		if err := os.WriteFile(name, []byte("abcd"), 0600); err != nil {
			t.Fatal(err)
		}
		j.parts[i] = &cacheEntry{Fragment: media.Fragment{Start: 28 + 4*float64(i), End: 32 + 4*float64(i), Seq: i, Size: 4}, path: name, used: time.Now()}
		p.used += 4
	}
	job, err := p.acquireLocked("film", "", media.QualityInfo{Version: "v1"}, profile, 36)
	if err != nil || job != j || job.demand != 48 || job.contains(28) || job.contains(50) {
		t.Fatal("unexpected cache reuse", err)
	}
	for _, key := range []string{"left", "right"} {
		child, stop := context.WithCancel(ctx)
		p.sessions[key] = &mediaSession{sid: key, connection: key, movie: "film", job: job, position: 35, ctx: child, cancel: stop}
	}
	p.withdraw("", "left")
	if !j.idle.IsZero() || ctx.Err() != nil || p.reserveLocked(cacheBudget) {
		t.Fatal("active viewer lost protected data")
	}
	p.sessions["right"].position = 53
	if !p.reserveLocked(cacheBudget-8) || j.parts[0] == nil || j.parts[1] != nil || j.parts[2] == nil {
		t.Fatal("failed to evict only old data")
	}
	p.withdraw("film", "")
	if ctx.Err() == nil || p.used != 0 || len(p.jobs)+len(p.sessions) != 0 {
		t.Fatal("task leaked after deletion")
	}
	if files, err := os.ReadDir(p.dir); err != nil || len(files) != 0 {
		t.Fatal("cache not cleaned", err)
	}
}

func TestAMFFallbackBeforeFirstFragmentOnly(t *testing.T) {
	p := newQualityPool(t.TempDir())
	ctx := context.Background()
	gpu := media.Transcoder{Encoder: "h264_amf", Acceleration: "d3d11"}
	init := filepath.Join(t.TempDir(), "init.part")
	if err := os.WriteFile(init, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	j := &encodeJob{transcoder: gpu, origin: 51.5, parts: map[int]*cacheEntry{
		0: {path: init, Fragment: media.Fragment{Size: 3}},
	}}
	p.used = 3
	p.jobs["amf"] = j
	if next, ok := p.fallback(ctx, j); !ok || next.Encoder != "h264_amf" || next.Acceleration != "" || j.transcoder != next || p.used != 0 || j.parts[0] != nil || j.origin != 51.5 {
		t.Fatalf("did not preserve AMF encoding or clear stale init: %+v", j)
	}
	p.jobs["another"] = &encodeJob{transcoder: media.Transcoder{Encoder: "libx264"}}
	if _, ok := p.fallback(ctx, j); ok {
		t.Fatal("second software job accepted")
	}
	delete(p.jobs, "another")
	if next, ok := p.fallback(ctx, j); !ok || next.Encoder != "libx264" || next.Acceleration != "" {
		t.Fatal(next)
	}
	if _, ok := p.fallback(ctx, j); ok {
		t.Fatal("retried software")
	}
	j.transcoder = gpu
	j.last = 1
	if _, ok := p.fallback(ctx, j); ok || j.transcoder != gpu {
		t.Fatal("switched after first media fragment")
	}
	j.last = 0
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, ok := p.fallback(cancelled, j); ok || j.transcoder != gpu {
		t.Fatal("restarted a cancelled run")
	}
}
