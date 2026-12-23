package main

import (
	"net/http"
	"testing"
	"time"
)

func TestServerTimeouts(t *testing.T) {
	s := newServer(":0", http.NotFoundHandler())
	if s.ReadHeaderTimeout <= 0 || s.ReadHeaderTimeout > 15*time.Second {
		t.Errorf("ReadHeaderTimeout = %v", s.ReadHeaderTimeout)
	}
	if s.ReadTimeout <= 0 || s.ReadTimeout > 30*time.Second {
		t.Errorf("ReadTimeout = %v", s.ReadTimeout)
	}
	if s.WriteTimeout < 30*time.Second || s.WriteTimeout > time.Minute {
		t.Errorf("WriteTimeout = %v", s.WriteTimeout)
	}
	// Heroku's router reuses idle connections for 90 seconds; closing sooner
	// races with its next request.
	if s.IdleTimeout <= 90*time.Second {
		t.Errorf("IdleTimeout = %v, want more than 90s", s.IdleTimeout)
	}
}
