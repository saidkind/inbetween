package server

import (
	"net/http"

	"inbetween/internal/httpx"
	"inbetween/internal/settings"
)

type byteRange struct {
	MinBytes int64 `json:"minBytes"`
	MaxBytes int64 `json:"maxBytes"`
}

type settingsView struct {
	RoomOrigin     string    `json:"roomOrigin,omitempty"`
	MaxUploadBytes int64     `json:"maxUploadBytes"`
	UploadRange    byteRange `json:"uploadRange"`
}

type serverSettings struct {
	store      *settings.Store
	roomOrigin string
}

func (s serverSettings) view(limit int64) settingsView {
	return settingsView{
		RoomOrigin:     s.roomOrigin,
		MaxUploadBytes: limit,
		UploadRange:    byteRange{MinBytes: settings.MinMaxUploadBytes, MaxBytes: settings.MaxMaxUploadBytes},
	}
}

// read serves every signed-in viewer: the upload form needs the limit to check
// a file before sending it.
func (s serverSettings) read(w http.ResponseWriter, r *http.Request) {
	limit, err := s.store.MaxUploadBytes()
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, s.view(limit))
}

func (s serverSettings) update(w http.ResponseWriter, r *http.Request) {
	var form struct {
		MaxUploadBytes int64 `json:"maxUploadBytes"`
	}
	if !httpx.ReadJSON(w, r, &form, "提交的上传上限无效。") {
		return
	}
	if err := s.store.SetMaxUploadBytes(form.MaxUploadBytes); err != nil {
		httpx.Failure(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, s.view(form.MaxUploadBytes))
}

func uploadLimitNote(limit int64) string {
	return "电影文件超过 " + settings.Describe(limit) + " 的上传上限，可请管理员在「服务器设置」里调整。"
}
