package server

import (
	"image/jpeg"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewUsesRequestedFrameAndDoesNotWriteMedia(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires ffmpeg")
	}
	dir := t.TempDir()
	db, accounts := testAccounts(t, dir)
	viewer := credentials{"viewer", "viewer-password"}
	if _, err := accounts.Bootstrap(viewer.Username, viewer.Password); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	folder := filepath.Join(dir, id)
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeMovie(folder, movie{ID: id, VideoName: "clip.mp4", Status: movieReady, Stream: streamIndexed}); err != nil {
		t.Fatal(err)
	}
	// One keyframe at zero. The frame changes from red to blue at 1.0 seconds.
	path := filepath.Join(folder, "video.mp4")
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=320x180:r=10:d=2",
		"-vf", "drawbox=c=blue:t=fill:enable='gte(t,1)'", "-c:v", "libx264", "-g", "60", "-sc_threshold", "0",
		"-movflags", "+frag_keyframe+delay_moov+default_base_moof+global_sidx", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %s %v", out, err)
	}
	handler, err := NewHandler(db, accounts, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	request := accountRequest(t, handler)
	url := "/api/movies/" + id + "/preview?ms="
	checkResponse(t, request("GET", url+"0", nil, nil, nil), http.StatusUnauthorized)
	cookie := request("POST", "/api/auth/login", viewer, nil, nil).Result().Cookies()[0]
	for _, bad := range []string{"", "-1", "NaN", "999999999999999"} {
		checkResponse(t, request("GET", url+bad, nil, cookie, nil), http.StatusBadRequest)
	}
	for _, tc := range []struct {
		ms   string
		blue bool
	}{
		{"0", false}, {"999", false}, {"1000", true}, {"1575&quick=1", false}, {"1575", true}, {"1999", true},
	} {
		w := request("GET", url+tc.ms, nil, cookie, nil)
		checkResponse(t, w, http.StatusOK)
		if w.Header().Get("Content-Type") != "image/jpeg" {
			t.Fatal("expected JPEG")
		}
		frame, err := jpeg.Decode(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		b := frame.Bounds()
		if b.Dx() > 384 || b.Dy() > 216 {
			t.Fatal("oversized preview", b)
		}
		red, _, blue, _ := frame.At(b.Dx()/2, b.Dy()/2).RGBA()
		if (blue > red) != tc.blue {
			t.Fatalf("wrong frame at %s, red %d blue %d", tc.ms, red, blue)
		}
	}
	files, err := os.ReadDir(folder)
	if err != nil || len(files) != 2 {
		t.Fatal("unexpected movie files", files, err)
	}
}
