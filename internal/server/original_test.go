package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"inbetween/internal/media"
)

func TestDefaultUploadStoresOnlyOriginal(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires FFmpeg")
	}
	f := setupStorage(t)
	path := filepath.Join(t.TempDir(), "film.mp4")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=160x90:r=24:d=2", "-c:v", "libx264", path).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	w := f.call("POST", "/api/movies/preflight", map[string]any{"name": "film.mp4", "size": len(data), "subtitleBytes": 1024}, f.user, nil)
	checkResponse(t, w, 200)
	var estimate struct {
		PeakBytes  int
		CanProcess bool
	}
	if err := json.Unmarshal(w.Body.Bytes(), &estimate); err != nil || estimate.PeakBytes != len(data)+1024 || !estimate.CanProcess {
		t.Fatal(estimate, err)
	}
	f.uploadFile(t, data, "?hevc=original&bytes=123", 400)
	f.uploadFile(t, []byte("invalid container"), "?hevc=original", 400)
	if movies, err := f.movies(); err != nil || len(movies) != 0 {
		t.Fatal(movies, err)
	}
	m := f.uploadFile(t, data, "", 201)
	if m.Stream != streamOriginal || m.Status != movieReady || m.DirectType != "video/mp4" || m.SourceSize != int64(len(data)) || m.Conversion != nil {
		t.Fatal(m)
	}
	dir := filepath.Join(f.dir, m.ID)
	f.resumeConversions()
	if len(f.storage.tasks) != 0 || len(f.pool.jobs) != 0 || len(f.pool.info) != 0 || f.storage.capacity().Pending != 0 {
		t.Fatal("upload or restart started media work or held disk space")
	}
	if raw, err := os.ReadFile(filepath.Join(dir, originalFile)); err != nil || !bytes.Equal(raw, data) {
		t.Fatal("original changed", err)
	}
	for _, name := range []string{"source", "video.mp4", "stream.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatal(name, err)
		}
	}
	req := httptest.NewRequest("GET", "/api/movies/"+m.ID+"/video", nil)
	req.SetPathValue("id", m.ID)
	req.SetPathValue("kind", "video")
	req.Header.Set("Range", "bytes=3-18")
	res := httptest.NewRecorder()
	f.media(res, req)
	if res.Code != 206 || res.Header().Get("Content-Type") != "video/mp4" || !bytes.Equal(res.Body.Bytes(), data[3:19]) {
		t.Fatal(res.Code, res.Header())
	}
	f.pool.disabled = true
	w = f.call("GET", "/api/movies/"+m.ID+"/qualities", nil, f.user, nil)
	checkResponse(t, w, 200)
	var q media.QualityInfo
	if err := json.Unmarshal(w.Body.Bytes(), &q); err != nil || !q.OnDemand || !q.Locked || len(q.Options) != 2 || q.Options[0].ID != "original" || q.Options[1].ID != "compatible" {
		t.Fatal(q, err)
	}
}

func TestOriginalLateHeaders(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires FFmpeg")
	}
	f := setupStorage(t)
	path := filepath.Join(t.TempDir(), "late.flv")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=160x90:r=24:d=4",
		"-f", "lavfi", "-i", "sine=d=4", "-c:v", "libx264", "-g", "48", "-bf", "2", "-c:a", "aac", path).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f.uploadNamed(t, "bad.flv", []byte("not a video"), "", 400)
	m := f.uploadNamed(t, "late.flv", data, "", 201)
	if m.Status != movieReady || m.SourceDetails != nil || len(m.AudioTracks) != 0 {
		t.Fatal(m)
	}
	ctx := context.Background()
	if err := f.resolveTracks(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	m, err = f.libraryMovie(m.ID)
	if err != nil || m.SourceDetails == nil || m.SourceDetails.Width != 160 || len(m.AudioTracks) != 1 {
		t.Fatal(m, err)
	}
	path = filepath.Join(f.dir, m.ID, originalFile)
	info, err := media.InspectOriginal(ctx, path, m.VideoName, "v")
	if err != nil {
		t.Fatal(err)
	}
	if err = info.SelectEncoder(ctx, "original"); err != nil {
		t.Fatal(err)
	}
	if err = media.EncodeStream(ctx, path, info, info.Options[0], 0, func(media.Fragment, []byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestOriginalAMFFallback(t *testing.T) {
	p := newQualityPool(t.TempDir())
	p.info["film"] = media.QualityInfo{OnDemand: true, BitDepth: 10}
	j := &encodeJob{movie: "film", transcoder: media.Transcoder{Encoder: "h264_amf", Acceleration: "d3d11"}}
	for _, want := range []media.Transcoder{{Encoder: "h264_amf", Acceleration: "d3d11-cpu"}, {Encoder: "h264_amf"}, {Encoder: "libx264"}} {
		if next, ok := p.fallback(context.Background(), j); !ok || next != want {
			t.Fatal(next, ok)
		}
	}
}

func TestOriginalSharedCacheReleasedWhenIdle(t *testing.T) {
	p := newQualityPool(t.TempDir())
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	info := media.QualityInfo{OnDemand: true, Version: "v1", Transcoder: media.Transcoder{Encoder: "copy"}}
	p.info["film"] = info
	q := media.Quality{ID: "original"}
	path := filepath.Join(t.TempDir(), "fragment")
	if err := os.WriteFile(path, []byte("123"), 0600); err != nil {
		t.Fatal(err)
	}
	j := &encodeJob{id: "j", movie: "film", version: info.Version, profile: q, transcoder: info.Transcoder, produced: 4, last: 1, done: true, cancel: stop,
		parts: map[int]*cacheEntry{1: {path: path, Fragment: media.Fragment{Seq: 1, Start: 0, End: 4, Size: 3}}}}
	p.jobs[j.id] = j
	p.used = 3
	for _, key := range []string{"first", "second"} {
		job, err := p.acquireLocked("film", "", info, q, 2)
		if err != nil || job != j {
			t.Fatal("did not reuse cached original", err)
		}
		child, cancel := context.WithCancel(ctx)
		p.sessions[key] = &mediaSession{sid: key, connection: key, movie: "film", job: job, ctx: child, cancel: cancel}
	}
	p.withdraw("", "first")
	if !j.idle.IsZero() || ctx.Err() != nil {
		t.Fatal("evicted a shared job")
	}
	p.withdraw("", "second")
	if j.idle.IsZero() {
		t.Fatal("job never became idle")
	}
	j.idle = time.Now().Add(-20 * time.Second)
	p.sweep()
	if ctx.Err() == nil || p.used != 0 || len(p.jobs) != 0 {
		t.Fatal("idle job was retained")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
