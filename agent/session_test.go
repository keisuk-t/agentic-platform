package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func multipartRequest(t *testing.T, names ...string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for _, name := range names {
		f, err := w.CreateFormFile("files", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("data")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.WriteField("session_id", "id"); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteField("prompt", "test"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/run", &body)
	r.Header.Set("Content-Type", w.FormDataContentType())
	return r
}

func TestUploadLimits(t *testing.T) {
	var req runRequest
	defer req.cleanup()
	if err := req.parse(httptest.NewRecorder(), multipartRequest(t, "a", "b"), 8, "multipart/form-data"); err != nil {
		t.Fatal(err)
	}
	if req.SessionID != "id" || req.Prompt != "test" || len(req.files) != 2 {
		t.Fatal("missing multipart fields")
	}
	for _, f := range req.files {
		data, err := io.ReadAll(io.NewSectionReader(f.file, 0, f.size))
		if err != nil || string(data) != "data" {
			t.Fatal("invalid staged file", err)
		}
	}
	s := session{uploaded: 3}
	if err := s.upload(t.Context(), req.files, 10); !errors.Is(err, errQuota) {
		t.Fatal(err)
	}
	s.files = map[string]int64{"a": 3}
	if err := s.upload(t.Context(), req.files, 20); !errors.Is(err, errDuplicate) {
		t.Fatal(err)
	}
	var tooLarge *http.MaxBytesError
	var over runRequest
	defer over.cleanup()
	if err := over.parse(httptest.NewRecorder(), multipartRequest(t, "a", "b"), 7, "multipart/form-data"); !errors.As(err, &tooLarge) {
		t.Fatal(err)
	}
}

func TestInvalidUploads(t *testing.T) {
	for _, names := range [][]string{{"a", "a"}, {"../a"}, {"/file"}, {"dir\\file"}, {".."}, {"."}, {""}} {
		var req runRequest
		err := req.parse(httptest.NewRecorder(), multipartRequest(t, names...), 100, "multipart/form-data")
		req.cleanup()
		if err == nil {
			t.Errorf("accepted %q", names)
		}
	}
}

func TestSessionLifecycle(t *testing.T) {
	handler := newHandler(nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/sessions", nil))
	var created struct {
		ID string `json:"session_id"`
	}
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &created) != nil || created.ID == "" {
		t.Fatal(w.Body.String())
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("DELETE", "/sessions/"+created.ID, nil))
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/run", strings.NewReader(`{"prompt":"x","session_id":"`+created.ID+`"}`)))
	if w.Code != 410 {
		t.Fatal(w.Code)
	}
}

func TestSessionReuseAndExpiry(t *testing.T) {
	var ss sessions
	id := ss.create()
	defer ss.remove(id)
	first, release, err := ss.acquire(id)
	if err != nil {
		t.Fatal(err)
	}
	first.files = map[string]int64{"a": 4}
	release()
	second, release, err := ss.acquire(id)
	if err != nil {
		t.Fatal(err)
	}
	if second != first || second.files["a"] != 4 {
		t.Error("session state lost")
	}
	release()
	first.mu.Lock()
	first.expires = time.Now().Add(-time.Second)
	first.mu.Unlock()
	if _, unlock, err := ss.acquire(id); err == nil {
		unlock()
		t.Fatal("expired session accepted")
	}
}

func TestCodeLimitCountsBytes(t *testing.T) {
	var s session
	_, err := s.runPython(t.Context(), strings.Repeat("é", 65536))
	if err == nil || !strings.Contains(err.Error(), "Split") || s.sandbox != nil {
		t.Fatal(err)
	}
}

func TestSessionCapacity(t *testing.T) {
	var ss sessions
	var id string
	for i := 0; i < maxSessions; i++ {
		id = ss.create()
		if id == "" {
			t.Fatal("unexpected session rejection")
		}
		defer ss.remove(id)
	}
	if ss.create() != "" {
		t.Fatal("session limit ignored")
	}
	ss.remove(id)
	next := ss.create()
	if next == "" {
		t.Fatal("deleted session still counts toward limit")
	}
	ss.remove(next)
}
