package main

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"
	"time"

	opensandbox "github.com/alibaba/OpenSandbox/sdks/sandbox/go"
	"github.com/google/uuid"
)

const (
	defaultImage = "agent-sandbox-python:dev"
	maxSessions  = 128
	idleTimeout  = 30 * time.Minute
	runTimeout   = 30 * time.Minute
	// Cover the longest run plus its subsequent idle period, even if the agent exits.
	sandboxTTL = runTimeout + idleTimeout + time.Minute
)

var errExpired = errors.New("session expired or unknown")

type session struct {
	mu       sync.Mutex
	expires  time.Time
	timer    *time.Timer
	sandbox  *opensandbox.Sandbox
	files    map[string]int64
	uploaded int64
}

type sessions struct {
	mu   sync.Mutex
	byID map[string]*session
}

func (ss *sessions) lookup(id string, remove bool) *session {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	s := ss.byID[id]
	if remove {
		delete(ss.byID, id)
	}
	return s
}

func (ss *sessions) create() string {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if len(ss.byID) >= maxSessions {
		return ""
	}
	if ss.byID == nil {
		ss.byID = make(map[string]*session)
	}
	id := uuid.NewString()
	s := &session{expires: time.Now().Add(idleTimeout)}
	s.mu.Lock()
	ss.byID[id] = s
	s.timer = time.AfterFunc(idleTimeout, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if remaining := time.Until(s.expires); remaining > 0 {
			s.timer.Reset(remaining)
			return
		}
		if ss.lookup(id, true) != nil {
			s.close()
		}
	})
	s.mu.Unlock()
	return id
}

// Lock for an entire agent run, including uploads and all tool calls.
// A queued request must recheck membership after a concurrent delete.
func (ss *sessions) acquire(id string) (*session, func(), error) {
	if id == "" {
		s := &session{}
		return s, s.close, nil
	}
	s := ss.lookup(id, false)
	if s == nil {
		return nil, nil, errExpired
	}
	s.mu.Lock()
	if ss.lookup(id, false) != s || time.Now().After(s.expires) {
		s.mu.Unlock()
		return nil, nil, errExpired
	}
	return s, func() {
		s.expires = time.Now().Add(idleTimeout)
		s.mu.Unlock()
	}, nil
}

func (ss *sessions) remove(id string) bool {
	s := ss.lookup(id, true)
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.timer.Stop()
	s.close()
	return true
}

func (s *session) close() {
	if s.sandbox == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.sandbox.Kill(ctx); err != nil {
		log.Printf("sandbox cleanup: %v", err)
	}
	s.sandbox.Close()
}

func (s *session) ensureSandbox(ctx context.Context) error {
	if s.sandbox != nil {
		return nil
	}
	ttl := int(sandboxTTL.Seconds())
	config := opensandbox.ConnectionConfig{}
	image := os.Getenv("SANDBOX_IMAGE")
	if image == "" {
		image = defaultImage
	}
	// The bundled Pool has a fixed image. Custom images require direct allocation.
	if pool := os.Getenv("SANDBOX_POOL"); pool != "" && image == defaultImage {
		sb, err := opensandbox.CreateSandbox(ctx, config, opensandbox.SandboxCreateOptions{
			Extensions:     map[string]string{"poolRef": pool},
			TimeoutSeconds: &ttl,
			ReadyTimeout:   5 * time.Second,
		})
		if err == nil {
			s.sandbox = sb
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("pool acquisition failed, creating sandbox directly: %v", err)
	}
	sb, err := opensandbox.CreateSandbox(ctx, config, opensandbox.SandboxCreateOptions{
		Image:            image,
		TimeoutSeconds:   &ttl,
		ResourceRequests: opensandbox.ResourceLimits{"cpu": "200m", "memory": "256Mi"},
	})
	if err != nil {
		return err
	}
	s.sandbox = sb
	return nil
}
