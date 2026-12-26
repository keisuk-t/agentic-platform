package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	opensandbox "github.com/alibaba/OpenSandbox/sdks/sandbox/go"
	"github.com/google/uuid"
)

var (
	errDuplicate = errors.New("file already exists in session")
	errQuota     = errors.New("session upload quota exceeded")
	errInvalid   = errors.New("invalid multipart field")
)

type upload struct {
	name string
	file *os.File
	size int64
}

func (req *runRequest) cleanup() {
	for _, f := range req.files {
		f.file.Close()
	}
	req.files = nil
}

// Stage on disk so multipart fields can arrive in any order. Unlink immediately
// so even a process crash cannot leave user data behind on the agent.
func (req *runRequest) stage(name string, src io.Reader, remaining int64) (int64, error) {
	f, err := os.CreateTemp("", "agent-upload-*")
	if err != nil {
		return 0, err
	}
	if err := os.Remove(f.Name()); err != nil {
		f.Close()
		return 0, err
	}
	n, err := io.Copy(f, io.LimitReader(src, remaining+1))
	if n > remaining {
		err = &http.MaxBytesError{Limit: remaining}
	}
	if err != nil {
		f.Close()
		return 0, err
	}
	req.files = append(req.files, upload{name, f, n})
	return n, nil
}

func validFilename(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return false
	}
	return utf8.ValidString(name) && !strings.ContainsAny(name, "/\\") && strings.IndexFunc(name, unicode.IsControl) < 0
}

func (req *runRequest) parse(w http.ResponseWriter, r *http.Request, limit int64, media string) error {
	if media != "multipart/form-data" {
		if err := json.NewDecoder(r.Body).Decode(req); err != nil || req.Prompt == "" {
			return errInvalid
		}
		return nil
	}
	const fieldLimit = 1 << 20
	r.Body = http.MaxBytesReader(w, r.Body, limit+2*fieldLimit)
	reader, err := r.MultipartReader()
	if err != nil {
		return err
	}
	names := map[string]bool{}
	fields := map[string]string{}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		key := part.FormName()
		_, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if err != nil {
			return err
		}
		name := params["filename"]
		switch key {
		case "prompt", "session_id":
			if _, seen := fields[key]; seen || name != "" {
				return errInvalid
			}
			data, err := io.ReadAll(io.LimitReader(part, fieldLimit+1))
			if err != nil {
				return err
			}
			if len(data) > fieldLimit {
				return &http.MaxBytesError{Limit: fieldLimit}
			}
			fields[key] = string(data)
		case "files":
			if !validFilename(name) || names[name] || len(names) >= 32 {
				return errInvalid
			}
			names[name] = true
			n, err := req.stage(name, part, limit)
			if err != nil {
				return err
			}
			limit -= n
		default:
			return errInvalid
		}
	}
	req.Prompt, req.SessionID = fields["prompt"], fields["session_id"]
	if req.Prompt == "" {
		return errInvalid
	}
	return nil
}

// Publish only complete batches. Hard links fail on existing destinations,
// including files created by Python. Names are JSON data, never Python source.
const publishFiles = `
import json, os, sys
os.makedirs('/tmp/data', exist_ok=True)
created = []
try:
    for src, name in json.loads(sys.argv[1]):
        dest = os.path.join('/tmp/data', name)
        try:
            os.link(src, dest)
        except FileExistsError:
            # A previous invocation may have finished before its response was lost.
            if os.path.islink(dest) or not os.path.samefile(src, dest):
                raise
        created.append(dest)
except OSError as exc:
    for dest in created:
        os.unlink(dest)
    if isinstance(exc, FileExistsError):
        sys.exit(17)
    raise
`

func (s *session) upload(ctx context.Context, files []upload, quota int64) error {
	if len(files) == 0 {
		return nil
	}
	if len(s.files)+len(files) > 128 {
		return errQuota
	}
	total := s.uploaded
	for _, f := range files {
		if _, ok := s.files[f.name]; ok {
			return errDuplicate
		}
		total += f.size
		if total > quota {
			return errQuota
		}
	}
	if err := s.ensureSandbox(ctx); err != nil {
		return fmt.Errorf("create sandbox: %w", err)
	}
	var paths []string
	var batch [][2]string
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = s.sandbox.DeleteFiles(cleanup, paths)
	}()
	for _, f := range files {
		tmp := "/tmp/" + uuid.NewString()
		paths = append(paths, tmp)
		batch = append(batch, [2]string{tmp, f.name})
		// execd parses the decimal digits of Mode as an octal string.
		err := s.sandbox.UploadFile(ctx, io.NewSectionReader(f.file, 0, f.size), opensandbox.UploadFileOptions{
			Metadata: opensandbox.FileMetadata{Path: tmp, Mode: 600},
		})
		if err != nil {
			return fmt.Errorf("upload: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Once started, finish publication and update the manifest even if the caller disconnects.
	args, _ := json.Marshal(batch)
	command := opensandbox.RunCommandRequest{
		Argv:    []string{"python3", "-I", "-c", publishFiles, string(args)},
		Timeout: 25000,
	}
	publish := func() (*opensandbox.Execution, error) {
		publishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return s.sandbox.RunCommandWithOpts(publishCtx, command, nil)
	}
	result, err := publish()
	if err != nil || result.ExitCode == nil {
		// Keep the unique staging links until we can confirm publication.
		result, err = publish()
		if err != nil {
			return fmt.Errorf("publish: %w", err)
		}
	}
	if result.ExitCode != nil && *result.ExitCode == 17 {
		return errDuplicate
	}
	if result.Error != nil || result.ExitCode == nil || *result.ExitCode != 0 {
		return errors.New("cannot publish uploaded files")
	}
	if s.files == nil {
		s.files = make(map[string]int64)
	}
	for _, f := range files {
		s.files[f.name] = f.size
	}
	s.uploaded = total
	return nil
}
