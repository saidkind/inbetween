package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
)

type InputError string

func (e InputError) Error() string { return string(e) }

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

type Problem struct {
	Status  int
	Message string
}

func (e Problem) Error() string { return e.Message }

func Failure(w http.ResponseWriter, err error) {
	status, message := http.StatusInternalServerError, "服务器未能保存或读取文件，请检查存储空间后重试。"
	var problem Problem
	var bad InputError
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &problem):
		status, message = problem.Status, problem.Message
	case errors.As(err, &tooLarge):
		status, message = http.StatusRequestEntityTooLarge, "上传内容超过大小限制。"
	case errors.Is(err, io.ErrUnexpectedEOF):
		status, message = http.StatusBadRequest, "上传中断，请重新上传。"
	case errors.As(err, &bad):
		status, message = http.StatusBadRequest, bad.Error()
	default:
		log.Printf("movie library: %v", err)
	}
	Error(w, status, message)
}

func Error(w http.ResponseWriter, status int, msg string) {
	JSON(w, status, map[string]string{"error": msg})
}
