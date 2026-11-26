package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"inbetween/internal/auth"
	"inbetween/internal/httpx"
)

const maxProfileBytes = 384 << 10 // A 256×256 RGBA thumbnail plus multipart overhead.

type chatAuthor struct {
	UserID int64 `json:"userId"`
	auth.Profile
}

// The browser crops the source photo. Only store a decoded, re-encoded thumbnail.
func avatarPNG(file io.ReadSeeker) ([]byte, error) {
	config, err := png.DecodeConfig(file)
	if err != nil || config.Width > 256 || config.Height > 256 {
		return nil, httpx.InputError("头像需要是最大 256 × 256 像素的 PNG 缩略图。")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, err := png.Decode(file)
	if err != nil {
		return nil, httpx.InputError("无法读取头像图片。")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *screenings) updateProfile(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxProfileBytes)
	if err := r.ParseMultipartForm(maxProfileBytes); err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			httpx.Failure(w, large)
		} else {
			httpx.Error(w, 400, "无法读取个人资料。")
		}
		return
	}
	defer r.MultipartForm.RemoveAll()
	names := r.MultipartForm.Value["nickname"]
	if len(names) != 1 {
		httpx.Error(w, 400, "请提交昵称。")
		return
	}
	name := strings.TrimSpace(names[0])
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 32 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		httpx.Error(w, 400, "昵称最多 32 个字符，不能包含控制字符。")
		return
	}
	files := r.MultipartForm.File["avatar"]
	remove := r.PostForm.Get("removeAvatar") == "true"
	if len(files) > 1 || (remove && len(files) != 0) {
		httpx.Error(w, 400, "请选择一项头像操作。")
		return
	}
	var thumbnail []byte
	if len(files) == 1 {
		file, err := files[0].Open()
		if err != nil {
			httpx.Failure(w, err)
			return
		}
		defer file.Close()
		thumbnail, err = avatarPNG(file)
		if err != nil {
			httpx.Failure(w, err)
			return
		}
	}
	profile, err := s.saveProfile(r.Context(), auth.CurrentUser(r).ID, name, thumbnail, remove)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, profile)
}

func (s *screenings) saveProfile(ctx context.Context, id int64, name string, avatar []byte, remove bool) (auth.Profile, error) {
	profile := auth.Profile{Nickname: name}
	if avatar != nil {
		profile.AvatarURL = fmt.Sprintf("/api/users/%d/avatar/%x", id, sha256.Sum256(avatar))
	}
	// Publish edits in commit order, including simultaneous saves from two devices.
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return profile, err
	}
	defer tx.Rollback()
	replace := remove || avatar != nil
	err = tx.QueryRowContext(ctx, `INSERT INTO user_profiles(user_id,nickname,avatar,avatar_url) VALUES(?,?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET nickname=excluded.nickname,
		avatar=CASE WHEN ? THEN excluded.avatar ELSE avatar END,
		avatar_url=CASE WHEN ? THEN excluded.avatar_url ELSE avatar_url END
		RETURNING avatar_url`, id, name, avatar, profile.AvatarURL, replace, replace).Scan(&profile.AvatarURL)
	if err != nil {
		return profile, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT room_id FROM room_messages WHERE user_id=?", id)
	if err != nil {
		return profile, err
	}
	defer rows.Close()
	var rooms []*room
	for rows.Next() {
		var roomID string
		if err := rows.Scan(&roomID); err != nil {
			return profile, err
		}
		if rm := s.rooms[roomID]; rm != nil {
			rooms = append(rooms, rm)
		}
	}
	if err := rows.Err(); err != nil {
		return profile, err
	}
	if err := tx.Commit(); err != nil {
		return profile, err
	}
	author := chatAuthor{UserID: id, Profile: profile}
	for _, rm := range rooms {
		rm.mu.Lock()
		rm.chatNotify(chatEvent{author: &author})
		rm.mu.Unlock()
	}
	return profile, nil
}

func (s *screenings) avatar(w http.ResponseWriter, r *http.Request) {
	var data []byte
	err := s.db.QueryRowContext(r.Context(), "SELECT avatar FROM user_profiles WHERE user_id=? AND avatar_url=?", r.PathValue("id"), r.URL.Path).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", fmt.Sprintf("%q", r.PathValue("hash")))
	http.ServeContent(w, r, "avatar.png", time.Time{}, bytes.NewReader(data))
}
