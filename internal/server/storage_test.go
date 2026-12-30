package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"inbetween/internal/media"
	"inbetween/internal/settings"
)

func TestSpaceReservationsConcurrent(t *testing.T) {
	var free int64 = 110
	s := &storage{reserve: 10, pending: map[*reservation]int64{}, measure: func(string) (int64, int64, error) { return 200, free, nil }}
	var group sync.WaitGroup
	claims := make(chan *reservation, 10)
	for i := 0; i < 10; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			b, err := s.claim(60)
			if err == nil {
				claims <- b
			} else if !errors.Is(err, errSpace) {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	if len(claims) != 1 || s.capacity().Available != 40 {
		t.Fatal("overcommitted", s.capacity())
	}
	hold := <-claims
	free -= 20
	if err := hold.resize(40); err != nil || s.capacity().Available != 40 {
		t.Fatal("double counted writes", err, s.capacity())
	}
	hold.release()
	if s.capacity().Pending != 0 {
		t.Fatal("leaked space")
	}
	s.measure = func(string) (int64, int64, error) { return 0, 0, os.ErrPermission }
	if _, err := s.claim(1); !errors.Is(err, errCapacity) {
		t.Fatal(err)
	}
}

type storageFixture struct {
	*screenings
	h                  http.Handler
	call               accountRequester
	admin, user, other *http.Cookie
}

func setupStorage(t *testing.T) *storageFixture {
	t.Helper()
	dir := t.TempDir()
	db, accounts := testAccounts(t, dir)
	store, err := settings.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	disk, err := newStorage(dir, store)
	if err != nil {
		t.Fatal(err)
	}
	disk.measure = func(string) (int64, int64, error) { return 100 << 30, 50 << 30, nil }
	l := library{dir: dir, storage: disk, settings: store}
	s, err := openScreenings(db, l)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.registerQuality(mux)
	s.registerStorage(mux)
	mux.HandleFunc("POST /api/movies", l.upload)
	mux.HandleFunc("POST /api/movies/preflight", l.preflight)
	mux.HandleFunc("GET /api/conversions", l.conversions)
	mux.HandleFunc("POST /api/movies/{id}/conversion/retry", l.retryConversion)
	login := func(name string, owner bool) *http.Cookie {
		c := credentials{name, "password-for-test"}
		if _, err := seedUser(accounts, c, owner); err != nil {
			t.Fatal(err)
		}
		w := accountRequest(t, http.HandlerFunc(accounts.Login))("POST", "/api/auth/login", c, nil, nil)
		checkResponse(t, w, 200)
		return w.Result().Cookies()[0]
	}
	h := accounts.Protect(mux)
	return &storageFixture{s, h, accountRequest(t, h), login("admin", true), login("alice", false), login("bob", false)}
}

func (f *storageFixture) uploadFile(t *testing.T, data []byte, params string, code int) movie {
	t.Helper()
	return f.uploadNamed(t, "film.mp4", data, params, code)
}

func (f *storageFixture) uploadNamed(t *testing.T, name string, data []byte, params string, code int) movie {
	t.Helper()
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	part, _ := form.CreateFormFile("video", name)
	part.Write(data)
	form.Close()
	req := httptest.NewRequest("POST", "/api/movies"+params, &b)
	req.AddCookie(f.user)
	req.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	checkResponse(t, w, code)
	var m movie
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestStoragePermissionsWaitingRestartAndRetry(t *testing.T) {
	f := setupStorage(t)
	const root = "/api/admin/storage"
	checkResponse(t, f.call("GET", root, nil, f.user, nil), 403)
	checkResponse(t, f.call("PUT", root, map[string]int64{"reserveBytes": 0}, f.user, nil), 403)
	checkResponse(t, f.call("PUT", root, map[string]int64{"reserveBytes": -1}, f.admin, nil), 400)
	checkResponse(t, f.call("PUT", root, map[string]int64{"reserveBytes": 49 << 30}, f.admin, nil), 200)
	if n, err := f.storage.store.DiskReserve(); err != nil || n != 49<<30 {
		t.Fatal(n, err)
	}
	preflight := func(size int64) map[string]any {
		w := f.call("POST", "/api/movies/preflight", map[string]any{"name": "film.mp4", "size": size, "hevc": "copy"}, f.user, nil)
		checkResponse(t, w, 200)
		var info map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		return info
	}
	if info := preflight(800 << 20); info["canUpload"] != true || info["canProcess"] != false || info["freeBytes"] != nil {
		t.Fatal(info)
	}
	if info := preflight(2 << 30); info["canUpload"] != false {
		t.Fatal(info)
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("FFmpeg not found")
	}
	path := filepath.Join(t.TempDir(), "a.mp4")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=160x96:r=10:d=4", "-c:v", "libx264", "-g", "20", path).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	data, _ := os.ReadFile(path)
	m := f.uploadFile(t, data, "?defer=1", 201)
	if m.Stage != "waiting_space" || m.Conversion == nil || !m.Conversion.CanRetry || m.Digest != "" {
		t.Fatal(m)
	}
	if preflight(m.SourceSize)["possibleDuplicate"] != true {
		t.Fatal("expected possible duplicate")
	}
	dup := f.uploadFile(t, data, "?defer=1", 201)
	if dup.Duplicate != m.ID {
		t.Fatal("missing digest match")
	}
	f.storage.tasks = make(map[string]*conversion)
	f.resumeConversions()
	if !f.storage.tasks[m.ID].paused() {
		t.Fatal("restarted paused job")
	}
	retry := "/api/movies/" + m.ID + "/conversion/retry"
	checkResponse(t, f.call("POST", retry, nil, f.other, nil), 403)
	checkResponse(t, f.call("PUT", root, map[string]int64{"reserveBytes": 50 << 30}, f.admin, nil), 200)
	checkResponse(t, f.call("POST", retry, nil, f.user, nil), 507)
	f.uploadFile(t, data, "?bytes=1", 507)
	if f.storage.capacity().Pending != 0 {
		t.Fatal("leaked space after denial")
	}
	source := filepath.Join(f.dir, m.ID, "source")
	if src, err := os.ReadFile(source); err != nil || !bytes.Equal(src, data) {
		t.Fatal("lost waiting source")
	}
	checkResponse(t, f.call("PUT", root, map[string]int64{"reserveBytes": 10 << 30}, f.admin, nil), 200)
	checkResponse(t, f.call("POST", retry, nil, f.user, nil), 202)
	checkResponse(t, f.call("POST", retry, nil, f.user, nil), 409)
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		f.storage.mu.Lock()
		done := f.storage.tasks[m.ID].done() && len(f.storage.pending) == 0
		f.storage.mu.Unlock()
		if done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	got, err := readMovie(filepath.Join(f.dir, m.ID))
	if err != nil || !got.playable() || got.Stage != "" {
		t.Fatal(got, err)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatal("source still present")
	}
	details := f.call("GET", root+"/movies/"+m.ID, nil, f.admin, nil)
	checkResponse(t, details, 200)
	var meta media.FileDetails
	if err := json.Unmarshal(details.Body.Bytes(), &meta); err != nil || meta.Width != 160 || meta.AudioTracks != 0 {
		t.Fatal(details.Body.String(), err)
	}
	w := f.call("GET", root, nil, f.admin, nil)
	checkResponse(t, w, 200)
	var inv inventory
	if err := json.Unmarshal(w.Body.Bytes(), &inv); err != nil || len(inv.Movies) != 2 || inv.Video == 0 || inv.Processing != int64(len(data)) {
		t.Fatal(inv, err)
	}
}

func TestStorageCleanupRechecksAndSkipsActive(t *testing.T) {
	f := setupStorage(t)
	create := func(name string) string {
		dir := filepath.Join(f.dir, ".upload-"+name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-25 * time.Hour)
		for filename, data := range map[string]string{"source": "abc", ".uploading": uploadMarker} {
			path := filepath.Join(dir, filename)
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			os.Chtimes(path, old, old)
		}
		os.Chtimes(dir, old, old)
		return dir
	}
	expired, active, changed, unknown := create("expired"), create("active"), create("changed"), create("unknown")
	f.storage.uploads[active] = true
	os.WriteFile(filepath.Join(unknown, "other"), []byte("keep"), 0600)
	p := f.pool
	newJob := func(name string) *encodeJob {
		_, stop := context.WithCancel(context.Background())
		path := filepath.Join(f.dir, name)
		os.WriteFile(path, []byte("test"), 0600)
		j := &encodeJob{id: name, idle: time.Now(), done: true, cancel: stop, parts: map[int]*cacheEntry{1: {Fragment: media.Fragment{Seq: 1, Size: 4}, path: path}}}
		p.jobs[name] = j
		p.used += 4
		return j
	}
	reused := newJob("reused")
	newJob("unused")
	endpoint := "/api/admin/storage/cleanup"
	checkResponse(t, f.call("POST", endpoint+"/preview", nil, f.user, nil), 403)
	w := f.call("POST", endpoint+"/preview", nil, f.admin, nil)
	var plan cleanupPlan
	if err := json.Unmarshal(w.Body.Bytes(), &plan); err != nil || plan.CacheBytes != 8 || plan.UploadBytes != 6 {
		t.Fatal(err, plan)
	}
	reused.idle = time.Time{}
	f.storage.uploads[changed] = true
	payload := map[string]any{"id": plan.ID, "cache": true, "uploads": true}
	w = f.call("POST", endpoint, payload, f.admin, nil)
	checkResponse(t, w, 200)
	if !strings.Contains(w.Body.String(), "\"removedBytes\":7") || p.used != 4 {
		t.Fatal(w.Body.String())
	}
	checkResponse(t, f.call("POST", endpoint, payload, f.admin, nil), 409)
	for _, path := range []string{active, changed, unknown, filepath.Join(f.dir, "reused")} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(path, err)
		}
	}
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Fatal("did not clean stale upload")
	}
}

func TestUploadReaderEnforcesSpaceWithoutDeclaredSize(t *testing.T) {
	s := &storage{pending: map[*reservation]int64{}, measure: func(string) (int64, int64, error) { return 2 << 20, 2 << 20, nil }}
	b, _ := s.claim(0)
	reader := &uploadReader{Reader: bytes.NewReader(make([]byte, 3<<20)), booking: b}
	if _, err := io.Copy(io.Discard, reader); !errors.Is(err, errSpace) {
		t.Fatal(err)
	}
	b.release()
}

func TestConversionSpaceLossProtectsUploadedSource(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("FFmpeg not found")
	}
	f := setupStorage(t)
	dir := filepath.Join(f.dir, strings.Repeat("8", 32))
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "source")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=160x96:r=10:d=4", "-c:v", "libx264", "-f", "mp4", source).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	st, _ := os.Stat(source)
	m := movie{Status: movieProcessing, VideoName: "test.mp4", ID: filepath.Base(dir), SourceSize: st.Size(), subtitleInfo: subtitleInfo{SubtitleName: "keep.srt"}}
	if err := writeMovie(dir, m); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "video.mp4")
	// Simulate a full disk only after FFmpeg starts writing its output.
	f.storage.measure = func(string) (int64, int64, error) {
		if _, err := os.Stat(output); err == nil {
			return 100 << 30, 0, nil
		}
		return 100 << 30, 50 << 30, nil
	}
	f.convert(dir, m, nil)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		f.storage.mu.Lock()
		ready := f.storage.tasks[m.ID].paused() && len(f.storage.pending) == 0
		f.storage.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	saved, err := readMovie(dir)
	if err != nil || saved.Stage != "waiting_space" || saved.Status != movieProcessing || saved.SubtitleName != "keep.srt" {
		t.Fatal(saved, err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("kept partial output")
	}
	if after, err := os.Stat(source); err != nil || after.Size() != st.Size() {
		t.Fatal("lost original source", err)
	}
}

func TestUploadBudgetDoesNotChargeExtraChunkAtEOF(t *testing.T) {
	for _, deferConversion := range []bool{true, false} {
		space := int64(19)
		if !deferConversion {
			space *= 2
		}
		s := &storage{pending: make(map[*reservation]int64), measure: func(string) (int64, int64, error) { return 1024, space, nil }}
		b, err := s.claim(space)
		if err != nil {
			t.Fatal(err)
		}
		reader := &uploadReader{Reader: bytes.NewReader(make([]byte, 19)), booking: b, expected: 19, deferred: deferConversion}
		if n, err := io.Copy(io.Discard, reader); err != nil || n != 19 {
			t.Fatal(n, err)
		}
		b.release()
	}
}
