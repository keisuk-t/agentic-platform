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
	idleTimeout = 30 * time.Minute
	runTimeout  = 30 * time.Minute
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
	byID sync.Map // opaque session ID -> *session
}

func (ss *sessions) create() string {
	id := uuid.NewString()
	s := &session{expires: time.Now().Add(idleTimeout)}
	s.mu.Lock()
	ss.byID.Store(id, s)
	s.timer = time.AfterFunc(idleTimeout, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if remaining := time.Until(s.expires); remaining > 0 {
			s.timer.Reset(remaining)
			return
		}
		if ss.byID.CompareAndDelete(id, s) {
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
	v, ok := ss.byID.Load(id)
	if !ok {
		return nil, nil, errExpired
	}
	s := v.(*session)
	s.mu.Lock()
	if _, ok := ss.byID.Load(id); !ok || time.Now().After(s.expires) {
		s.mu.Unlock()
		return nil, nil, errExpired
	}
	return s, func() {
		s.expires = time.Now().Add(idleTimeout)
		s.mu.Unlock()
	}, nil
}

func (ss *sessions) remove(id string) bool {
	v, ok := ss.byID.LoadAndDelete(id)
	if !ok {
		return false
	}
	s := v.(*session)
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
	if pool := os.Getenv("SANDBOX_POOL"); pool != "" {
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
	image := os.Getenv("SANDBOX_IMAGE")
	if image == "" {
		image = "agent-sandbox-python:dev"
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
