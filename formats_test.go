package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestLegacyStyledSubtitle(t *testing.T) {
	script := "[V4 Styles]\nFormat: Name, Alignment\nStyle: Default,6\n[Events]\n" +
		"Format: Marked,Start,End,Style,Name,MarginL,MarginR,MarginV,Effect,Text\n" +
		"Dialogue: Marked=1,0:00:01.20,0:00:04.00,Default,,0,0,0,,{\\b1}你好,world\\N两行"
	units := utf16.Encode([]rune(script))
	buf := []byte{0xff, 0xfe}
	for _, u := range units {
		buf = binary.LittleEndian.AppendUint16(buf, u)
	}
	dir := t.TempDir()
	if err := saveSubtitle(context.Background(), dir, "台词.SSA", strings.NewReader(string(buf))); err != nil {
		t.Fatal(err)
	}
	ass, err := os.ReadFile(filepath.Join(dir, "subtitles.ass"))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"Style: Default,8", "Format: Layer,Start", "Dialogue: 0,0:00:01.20", "{\\b1}你好,world\\N两行"} {
		if !strings.Contains(string(ass), part) {
			t.Errorf("missing %q in %s", part, ass)
		}
	}
	if _, err := prepareScript(strings.Replace(script, "0:00:04.00", "0:00:00.20", 1)); err == nil {
		t.Fatal("accepted reversed dialogue timestamps")
	}
}

func TestMKVConversion(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires FFmpeg")
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=s=64x48:r=10",
		"-f", "lavfi", "-i", "sine=frequency=440", "-t", "0.5", "-c:v", "mpeg4", "-c:a", "ac3", "-f", "matroska", source)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %s, %v", out, err)
	}
	if err := prepareVideo(context.Background(), dir, "matroska"); err != nil {
		t.Fatal(err)
	}
	info, err := probe(context.Background(), filepath.Join(dir, "video.mp4"), "mov", false)
	if err != nil {
		t.Fatal(err)
	}
	if v, a := info.primary("video"), info.primary("audio"); v == nil || v.Codec != "h264" || a == nil || a.Codec != "aac" {
		t.Fatalf("unexpected streams: %+v", info.Streams)
	}
}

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
	library{dir}.media(w, r)
	if w.Code != 206 || w.Header().Get("Content-Type") != "video/webm" || w.Body.String() != "old" {
		t.Fatalf("old room range response: %d, %v, %s", w.Code, w.Header(), w.Body)
	}
}

func TestMissingMovieHeader(t *testing.T) {
	dir := t.TempDir()
	err := saveMovie(filepath.Join(dir, "source"), "partial.MKV", bytes.NewReader(make([]byte, 32)))
	var bad inputError
	if !errors.As(err, &bad) || bad.message != incompleteMedia {
		t.Fatalf("expected an incomplete movie error, got %v", err)
	}
}

func TestDamagedClusterDoesNotPublishRoom(t *testing.T) {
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
	l := library{t.TempDir()}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	video, _ := form.CreateFormFile("video", "clip.mkv")
	video.Write(data)
	sub, _ := form.CreateFormFile("subtitle", "dialog.srt")
	io.WriteString(sub, "1\n00:00:00,000 --> 00:00:01,000\nText")
	form.Close()
	r := httptest.NewRequest("POST", "/api/movies", &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	l.upload(w, r)
	entries, err := os.ReadDir(l.dir)
	if err != nil || len(entries) != 0 || w.Code != 400 || !strings.Contains(w.Body.String(), incompleteMedia) {
		t.Fatalf("status %d, response %s, entries %v, error %v", w.Code, w.Body, entries, err)
	}
}
