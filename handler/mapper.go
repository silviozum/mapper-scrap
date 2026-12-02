package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"mapper/model"
	"mapper/scraper"
	"mapper/service"
)

// maxBodyBytes caps the request body; a valid payload is a few hundred bytes.
const maxBodyBytes = 1 << 20

type MapperHandler struct {
	service *service.MapperService
}

func NewMapperHandler(svc *service.MapperService) *MapperHandler {
	return &MapperHandler{service: svc}
}

func (h *MapperHandler) Create(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "failed to read body", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	var payload model.MapperRequest
	if err := json.Unmarshal(body, &payload); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	if err := payload.Validate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	timeout := scraper.TimeoutFor(payload.Limit)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), timeout)
	defer cancel()

	result, err := h.service.Process(ctx, payload)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(result)
}
