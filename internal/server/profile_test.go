package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"inbetween/internal/auth"
)

func TestChatProfileAndAvatar(t *testing.T) {
	f := newChatFixture(t)
	request := accountRequest(t, f.handler)
	save := func(cookie *http.Cookie, name string, avatar []byte, remove bool, status int) auth.Profile {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		form.WriteField("nickname", name)
		if avatar != nil {
			part, _ := form.CreateFormFile("avatar", "photo.png")
			part.Write(avatar)
		}
		if remove {
			form.WriteField("removeAvatar", "true")
		}
		form.Close()
		r := httptest.NewRequest("PUT", "/api/auth/profile", &body)
		r.Header.Set("Content-Type", form.FormDataContentType())
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		checkResponse(t, w, status)
		var profile auth.Profile
		if status == 200 && json.Unmarshal(w.Body.Bytes(), &profile) != nil {
			t.Fatal("invalid profile response")
		}
		return profile
	}
	room := "/api/rooms/" + f.roomID + "/messages"
	checkResponse(t, request("POST", room, map[string]string{"body": "历史消息"}, f.viewer, nil), 201)
	var pngData bytes.Buffer
	png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 3, 3)))
	save(nil, "夜场", pngData.Bytes(), false, 401)
	profile := save(f.viewer, " 夜场 ", pngData.Bytes(), false, 200)
	if profile.Nickname != "夜场" || profile.AvatarURL == "" {
		t.Fatalf("unexpected saved profile: %+v", profile)
	}
	checkResponse(t, request("GET", profile.AvatarURL, nil, nil, nil), 401)
	img := request("GET", profile.AvatarURL, nil, f.owner, nil)
	checkResponse(t, img, 200)
	if _, err := png.Decode(img.Body); err != nil {
		t.Fatal(err)
	}
	checkResponse(t, request("GET", profile.AvatarURL, nil, f.owner, map[string]string{"If-None-Match": img.Header().Get("ETag")}), 304)

	save(f.viewer, "不应生效", []byte("invalid"), false, 400)
	save(f.viewer, strings.Repeat("字", 33), nil, false, 400)
	kept := save(f.viewer, "星河", nil, false, 200)
	if kept.AvatarURL != profile.AvatarURL {
		t.Fatal("nickname edit lost the avatar")
	}
	var messages []chatMessage
	read := request("GET", room, nil, f.owner, nil)
	checkResponse(t, read, 200)
	if err := json.Unmarshal(read.Body.Bytes(), &messages); err != nil || len(messages) != 1 || messages[0].Profile != kept || messages[0].Username != "viewer" {
		t.Fatalf("unexpected history: %+v, %v", messages, err)
	}
	var posted chatMessage
	w := request("POST", room, map[string]string{"body": "新消息"}, f.viewer, nil)
	checkResponse(t, w, 201)
	if err := json.Unmarshal(w.Body.Bytes(), &posted); err != nil || posted.Profile != kept {
		t.Fatalf("new message: %+v, %v", posted, err)
	}
	for _, cookie := range []*http.Cookie{f.viewer, f.owner} {
		var me auth.User
		w := request("GET", "/api/auth/me", nil, cookie, nil)
		checkResponse(t, w, 200)
		if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil {
			t.Fatal(err)
		}
		if (cookie == f.viewer && me.Profile != kept) || (cookie == f.owner && me.Profile != (auth.Profile{})) {
			t.Fatalf("unexpected current user %+v", me)
		}
	}
	if got := save(f.viewer, "", nil, true, 200); got != (auth.Profile{}) {
		t.Fatalf("reset returned %+v", got)
	}
	checkResponse(t, request("GET", profile.AvatarURL, nil, f.owner, nil), 404)
}
