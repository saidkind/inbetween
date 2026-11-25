package server

import (
	"net/http"

	"inbetween/internal/auth"
	"inbetween/internal/voice"
)

func (s *screenings) voice(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	user := auth.CurrentUser(r)
	rm.voice.Serve(w, r, voice.Member{ID: user.ID, Username: user.Username})
}
