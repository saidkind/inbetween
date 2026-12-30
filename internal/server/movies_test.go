package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOldWebMRoomStillStreams(t *testing.T) {
	dir := t.TempDir()
	id := strings.Repeat("b", 32)
	if err := os.Mkdir(filepath.Join(dir, id), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id, "video.webm"), []byte("old-data"), 0600); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/api/movies/"+id+"/video", nil)
	r.SetPathValue("id", id)
	r.SetPathValue("kind", "video")
	r.Header.Set("Range", "bytes=0-2")
	w := httptest.NewRecorder()
	library{dir: dir}.media(w, r)
	if w.Code != 206 || w.Header().Get("Content-Type") != "video/webm" || w.Body.String() != "old" {
		t.Fatalf("old room range response: %d, %v, %s", w.Code, w.Header(), w.Body)
	}
}

func TestDamagedClusterIsRejectedInTheBackground(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires FFmpeg")
	}
	input := filepath.Join(t.TempDir(), "clip.mkv")
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=96x64:r=10",
		"-t", "5", "-c:v", "libx264", "-g", "5", "-cluster_time_limit", "500", input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %s, %v", out, err)
	}
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	clusterID := []byte{0x1f, 0x43, 0xb6, 0x75}
	first := bytes.Index(data, clusterID)
	last := bytes.LastIndex(data, clusterID)
	if first < 0 || first == last {
		t.Fatal("fixture should contain several clusters")
	}
	// Keep the EBML header and original file size, as with a partial download.
	clear(data[last : last+12])
	l := testLibrary(t, t.TempDir())
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	video, _ := form.CreateFormFile("video", "clip.mkv")
	video.Write(data)
	sub, _ := form.CreateFormFile("subtitle", "dialog.srt")
	io.WriteString(sub, "1\n00:00:00,000 --> 00:00:01,000\nText")
	second, _ := form.CreateFormFile("subtitle", "another.vtt")
	io.WriteString(second, "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nAlternate")
	form.Close()
	r := httptest.NewRequest("POST", "/api/movies?hevc=copy", &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	l.upload(w, r)
	var uploaded movie
	if err := json.Unmarshal(w.Body.Bytes(), &uploaded); err != nil || len(uploaded.Tracks) != 2 {
		t.Fatal("combined upload lost subtitles", err)
	}
	// The upload no longer waits for the conversion, so the damaged file is
	// reported through the movie status instead of the response.
	if w.Code != http.StatusCreated {
		t.Fatalf("upload returned %d: %s", w.Code, w.Body)
	}
	var failed movie
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		entries, err := os.ReadDir(l.dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 {
			t.Fatalf("library entries after upload: %v", entries)
		}
		m, err := readMovie(filepath.Join(l.dir, entries[0].Name()))
		if err != nil {
			t.Fatal(err)
		}
		if m.Status == movieFailed {
			failed = m
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if failed.Status != movieFailed || !strings.Contains(failed.Error, "电影文件缺少或损坏了部分数据") {
		t.Fatalf("conversion status %q, error %q", failed.Status, failed.Error)
	}
	if _, err := os.Stat(filepath.Join(l.dir, failed.ID, "source")); !os.IsNotExist(err) {
		t.Fatal("a rejected upload kept its source file")
	}
}

// fixedLimit stands in for the administrator's setting so the test can upload
// a few KiB instead of GiB.
type fixedLimit int64

func (f fixedLimit) MaxUploadBytes() (int64, error) { return int64(f), nil }

func TestUploadRejectsMovieOverConfiguredLimit(t *testing.T) {
	dir := t.TempDir()
	l := library{dir: dir, settings: fixedLimit(1024)}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	video, _ := form.CreateFormFile("video", "clip.mp4")
	video.Write(bytes.Repeat([]byte("x"), 4096))
	form.Close()
	req := httptest.NewRequest("POST", "/api/movies", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	rec := httptest.NewRecorder()
	l.upload(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "1 KiB") {
		t.Fatalf("oversized upload returned %d, %s", rec.Code, rec.Body)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("oversized upload left files: %v, %v", files, err)
	}
}

func TestFailedPairLeavesLibraryEmpty(t *testing.T) {
	l := testLibrary(t, t.TempDir())
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	video, _ := form.CreateFormFile("video", "clip.mp4")
	video.Write([]byte("\x00\x00\x00\x18ftypisom"))
	subtitle, _ := form.CreateFormFile("subtitle", "dialog.srt")
	subtitle.Write([]byte("invalid"))
	form.Close()
	req := httptest.NewRequest("POST", "/api/movies", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	rec := httptest.NewRecorder()
	l.upload(rec, req)
	files, err := os.ReadDir(l.dir)
	if err != nil || rec.Code != http.StatusBadRequest || len(files) != 0 {
		t.Fatalf("failed upload returned %d, library entries %v, error %v", rec.Code, files, err)
	}
}

func TestUpgradeLegacyMovieAndServeIndex(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires FFmpeg")
	}
	l := library{dir: t.TempDir()}
	m := movie{ID: strings.Repeat("a", 32), Status: movieReady, Stream: "ready"}
	dir := filepath.Join(l.dir, m.ID)
	if err := os.MkdirAll(filepath.Join(dir, "stream"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeMovie(dir, m); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "video.mp4")
	if err := os.WriteFile(path, []byte("bad input"), 0600); err != nil {
		t.Fatal(err)
	}
	l.resumeConversions()
	if _, err := os.Stat(filepath.Join(dir, "stream")); err != nil {
		t.Fatal("lost fragments after failed upgrade")
	}
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=s=96x64:r=10:d=7", "-c:v", "libx264", "-g", "30", "-movflags", "+faststart", path).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	l.resumeConversions()
	if _, err := os.Stat(filepath.Join(dir, "stream")); !os.IsNotExist(err) {
		t.Fatal("old fragments survived upgrade")
	}
	upgraded, err := readMovie(dir)
	if err != nil || upgraded.Stream != streamIndexed || !upgraded.playable() {
		t.Fatal("movie not ready after upgrade")
	}
	r := httptest.NewRequest("GET", "/api/movies/"+m.ID+"/stream", nil)
	r.SetPathValue("id", m.ID)
	w := httptest.NewRecorder()
	l.streamInfo(w, r)
	var index struct {
		Status         string
		InitSize, Size int64
		Segments       []struct{ Offset, Size int64 }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &index); err != nil || index.Status != "ready" || index.InitSize == 0 || len(index.Segments) < 2 {
		t.Fatal("missing stream index", w.Body.String())
	}
	for _, segment := range index.Segments {
		r := httptest.NewRequest("GET", "/api/movies/"+m.ID+"/video", nil)
		r.SetPathValue("id", m.ID)
		r.SetPathValue("kind", "video")
		r.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", segment.Offset, segment.Offset+segment.Size-1))
		w := httptest.NewRecorder()
		l.media(w, r)
		if w.Code != 206 || int64(w.Body.Len()) != segment.Size || string(w.Body.Bytes()[4:8]) != "moof" {
			t.Fatal("incorrect range response")
		}
	}
}
