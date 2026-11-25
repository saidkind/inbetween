package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

func ReadJSON(w http.ResponseWriter, r *http.Request, value any, message string) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil || !errors.Is(d.Decode(&struct{}{}), io.EOF) {
		Error(w, http.StatusBadRequest, message)
		return false
	}
	return true
}
