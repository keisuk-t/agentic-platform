package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"
	"os"
	"strconv"
	"sync"

	opensandbox "github.com/alibaba/OpenSandbox/sdks/sandbox/go"
)

func maxUploadBytes() int64 {
	value := os.Getenv("MAX_UPLOAD_MIB")
	if value == "" {
		return 100 << 20
	}
	mib, err := strconv.ParseInt(value, 10, 32)
	if err != nil || mib <= 0 {
		log.Fatal("MAX_UPLOAD_MIB must be a positive integer")
	}
	return mib << 20
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// Bound aggregate staging space even when the client puts session_id last.
const maxStagedRequests = 4

func newHandler(client *CodexClient) http.Handler {
	ss := &sessions{}
	limit := maxUploadBytes()
	slots := make(chan struct{}, maxStagedRequests)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("POST /sessions", func(w http.ResponseWriter, r *http.Request) {
		id := ss.create()
		if id == "" {
			respond(w, http.StatusTooManyRequests, runResponse{Error: "session capacity reached"})
			return
		}
		respond(w, http.StatusCreated, map[string]string{"session_id": id})
	})
	mux.HandleFunc("DELETE /sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !ss.remove(r.PathValue("id")) {
			respond(w, 410, runResponse{Error: errExpired.Error()})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /run", func(w http.ResponseWriter, r *http.Request) {
		var req runRequest
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if media == "multipart/form-data" {
			select {
			case slots <- struct{}{}:
			default:
				respond(w, http.StatusTooManyRequests, runResponse{Error: "too many concurrent uploads"})
				return
			}
		}
		cleanup := sync.OnceFunc(func() {
			req.cleanup()
			if media == "multipart/form-data" {
				<-slots
			}
		})
		defer cleanup()
		if err := req.parse(w, r, limit, media); err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				respond(w, 413, runResponse{Error: "request limit exceeded"})
				return
			}
			respond(w, 400, runResponse{Error: "invalid prompt, session_id or files"})
			return
		}
		s, release, err := ss.acquire(req.SessionID)
		if err != nil {
			respond(w, 410, runResponse{Error: err.Error()})
			return
		}
		defer release()
		ctx, cancel := context.WithTimeout(r.Context(), runTimeout)
		defer cancel()
		if s.sandbox != nil {
			if _, err := s.sandbox.Renew(ctx, sandboxTTL); err != nil {
				var apiErr *opensandbox.APIError
				if errors.As(err, &apiErr) && apiErr.StatusCode == 404 {
					respond(w, 410, runResponse{Error: "sandbox no longer exists"})
				} else {
					respond(w, 502, runResponse{Error: "cannot renew existing sandbox"})
				}
				return
			}
		}
		if err := s.upload(ctx, req.files, limit*5); err != nil {
			status := http.StatusBadGateway
			switch {
			case errors.Is(err, errDuplicate):
				status = 409
			case errors.Is(err, errQuota):
				status = 413
			}
			respond(w, status, runResponse{Error: err.Error()})
			return
		}
		cleanup()
		result, err := s.runAgent(ctx, client, req.Prompt)
		if err != nil {
			respond(w, 500, runResponse{Error: err.Error()})
			return
		}
		respond(w, 200, runResponse{Result: result})
	})
	return mux
}
