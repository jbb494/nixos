package main

import (
	"log"
	"sync"
)

// session is one phone streaming to us: its WebSocket carries H.264 (Annex B) as binary messages, which go
// straight into a decoder.
type session struct {
	c    *client
	srv  *server
	mu   sync.Mutex
	dec  *decoder
	once sync.Once
}

func (srv *server) newSession(c *client) (*session, error) {
	dec, err := startDecoder(srv.cfg, srv.sink.submit)
	if err != nil {
		return nil, err
	}
	return &session{c: c, srv: srv, dec: dec}, nil
}

// write feeds the decoder. If ffmpeg died (corrupt input), a fresh one is started and the phone is asked
// for a keyframe, as the new decoder can't start mid-stream.
func (s *session) write(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dec == nil {
		return
	}
	if err := s.dec.write(b); err == nil {
		return
	}
	log.Print("phone: decoder stopped, restarting it")
	s.dec.close()
	dec, err := startDecoder(s.srv.cfg, s.srv.sink.submit)
	if err != nil {
		log.Printf("decoder: %v", err)
		s.dec = nil
		return
	}
	s.dec = dec
	go s.c.send(map[string]any{"type": "keyframe"})
}

func (s *session) close() {
	s.once.Do(func() {
		s.mu.Lock()
		if s.dec != nil {
			s.dec.close()
			s.dec = nil
		}
		s.mu.Unlock()
	})
}
