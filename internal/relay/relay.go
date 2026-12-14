package relay

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"wisp/internal/mailbox"
)

type Config struct {
	DeviceDir      string
	DataDir        string
	TTL            time.Duration
	MaxMessage     int64
	MaxBoxBytes    int64
	MaxBoxMessages int
	PutsPerMinute  int
}

func DefaultConfig(dir string) Config {
	return Config{
		DataDir:        dir,
		TTL:            30 * 24 * time.Hour,
		MaxMessage:     mailbox.MaxEnvelope,
		MaxBoxBytes:    256 << 20,
		MaxBoxMessages: 5000,
		PutsPerMinute:  600,
	}
}

type window struct {
	start time.Time
	count int
}

type Server struct {
	cfg       Config
	now       func() time.Time
	mu        sync.Mutex
	rates     map[string]*window
	requests  map[string]int64
	nextSweep int64
}

func New(cfg Config) (*Server, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, err
	}
	return &Server{cfg: cfg, now: time.Now, rates: make(map[string]*window), requests: make(map[string]int64)}, nil
}

func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.serve) }

func (s *Server) RestrictedHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.route(w, r, true) })
}
func (s *Server) deviceAllowed(addr string, registered bool) bool {
	if !mailbox.ValidAddr(addr) {
		return false
	}
	if s.cfg.DeviceDir == "" {
		return !registered
	}
	data, err := os.ReadFile(filepath.Join(s.cfg.DeviceDir, addr))
	if errors.Is(err, os.ErrNotExist) {
		return !registered
	}
	return err == nil && strings.HasPrefix(string(data), "active ")
}
func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	http.Error(w, msg, status)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.route(w, r, false)
}
func (s *Server) route(w http.ResponseWriter, r *http.Request, registered bool) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if registered && r.URL.Path != "/v1/time" && r.Header.Get("X-Wisp-Nonce") == "" {
		fail(w, 401, "signed v2 request required")
		return
	}
	if len(parts) >= 3 && parts[0] == "v2" && parts[1] == "keys" {
		s.prekeys(w, r, parts, registered)
		return
	}
	if len(parts) >= 3 && parts[0] == "v1" && parts[1] == "box" {
		if !s.deviceAllowed(parts[2], registered) {
			fail(w, http.StatusForbidden, "device unavailable")
			return
		}
		if r.Method == http.MethodPut && (registered || r.Header.Get("X-Wisp-Pub") != "") {
			pub, err := base64.StdEncoding.DecodeString(r.Header.Get("X-Wisp-Pub"))
			if err != nil || len(pub) != 32 || !s.deviceAllowed(mailbox.Addr(pub), registered) {
				fail(w, http.StatusForbidden, "device unavailable")
				return
			}
			if !s.authorized(w, r, mailbox.Addr(pub)) {
				return
			}
		}
	}
	switch {
	case len(parts) == 2 && parts[0] == "v1" && parts[1] == "time" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]int64{"now": s.now().Unix()})

	case len(parts) == 3 && parts[0] == "v1" && parts[1] == "box":
		if !mailbox.ValidAddr(parts[2]) {
			fail(w, http.StatusBadRequest, "bad mailbox")
			return
		}
		if r.Method != http.MethodGet {
			fail(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !s.authorized(w, r, parts[2]) {
			return
		}
		s.list(w, parts[2])

	case len(parts) == 4 && parts[0] == "v1" && parts[1] == "box":
		addr, id := parts[2], parts[3]
		if !mailbox.ValidAddr(addr) || !mailbox.ValidID(id) {
			fail(w, http.StatusBadRequest, "bad mailbox or id")
			return
		}
		switch r.Method {
		case http.MethodPut:
			s.put(w, r, addr, id)
		case http.MethodGet:
			if s.authorized(w, r, addr) {
				s.get(w, addr, id)
			}
		case http.MethodDelete:
			if s.authorized(w, r, addr) {
				s.remove(w, addr, id)
			}
		default:
			fail(w, http.StatusMethodNotAllowed, "method not allowed")
		}

	default:
		fail(w, http.StatusNotFound, "not found")
	}
}

func (s *Server) authorized(w http.ResponseWriter, r *http.Request, addr string) bool {
	now := s.now().Unix()
	var err error
	if r.Header.Get("X-Wisp-Nonce") != "" {
		err = mailbox.VerifyHTTP(r, addr, now)
		if err == nil && !s.recordRequest(addr+"/"+r.Header.Get("X-Wisp-Nonce"), now) {
			err = mailbox.ErrUnauthorized
		}
	} else {
		err = mailbox.VerifyRequest(r.Method, r.URL.Path,
			r.Header.Get("X-Wisp-Pub"), r.Header.Get("X-Wisp-Ts"), r.Header.Get("X-Wisp-Sig"),
			addr, s.now().Unix())
	}
	if err != nil {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return false
	}
	return true
}

func (s *Server) recordRequest(key string, now int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now >= s.nextSweep {
		for k, expires := range s.requests {
			if expires < now {
				delete(s.requests, k)
			}
		}
		s.nextSweep = now + 15
	}
	if _, used := s.requests[key]; used || len(s.requests) >= 100000 {
		return false
	}
	s.requests[key] = now + 2*mailbox.MaxClockSkew
	return true
}

func (s *Server) allow(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	win := s.rates[host]
	if win == nil || now.Sub(win.start) >= time.Minute {
		win = &window{start: now}
		s.rates[host] = win
	}
	win.count++
	return win.count <= s.cfg.PutsPerMinute
}

func (s *Server) boxDir(addr string) string { return filepath.Join(s.cfg.DataDir, addr) }

func dirStats(dir string) (count int, size int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".msg") {
			continue
		}
		if info, err := e.Info(); err == nil {
			count++
			size += info.Size()
		}
	}
	return
}

func (s *Server) put(w http.ResponseWriter, r *http.Request, addr, id string) {
	if !s.allow(r) {
		fail(w, http.StatusTooManyRequests, "too many requests")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.cfg.MaxMessage))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "message too large")
		return
	}
	if r.Header.Get("X-Wisp-Nonce") != "" && !mailbox.BodyMatches(r, data) {
		fail(w, 401, "body mismatch")
		return
	}
	if len(data) < 64 {
		fail(w, http.StatusBadRequest, "message too small")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	dir := s.boxDir(addr)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fail(w, http.StatusInternalServerError, "storage error")
		return
	}
	final := filepath.Join(dir, id+".msg")
	if _, err := os.Stat(final); err == nil {
		if err := s.syncBox(dir); err != nil {
			fail(w, http.StatusInternalServerError, "storage error")
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	count, size := dirStats(dir)
	if count >= s.cfg.MaxBoxMessages || size+int64(len(data)) > s.cfg.MaxBoxBytes {
		fail(w, http.StatusInsufficientStorage, "mailbox is full")
		return
	}
	tmp := filepath.Join(dir, id+".tmp")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err == nil {
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}
	if err == nil {
		err = os.Rename(tmp, final)
	}
	if err == nil {
		err = s.syncBox(dir)
	}
	if err != nil {
		_ = os.Remove(tmp)
		fail(w, http.StatusInternalServerError, "storage error")
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) syncBox(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	for _, path := range []string{dir, s.cfg.DataDir} {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		err = f.Sync()
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func (s *Server) list(w http.ResponseWriter, addr string) {
	out := []mailbox.Entry{}
	entries, _ := os.ReadDir(s.boxDir(addr))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".msg") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, mailbox.Entry{ID: strings.TrimSuffix(name, ".msg"), Size: info.Size(), Time: info.ModTime().Unix()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time < out[j].Time })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) get(w http.ResponseWriter, addr, id string) {
	data, err := os.ReadFile(filepath.Join(s.boxDir(addr), id+".msg"))
	if err != nil {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(data)
}

func (s *Server) remove(w http.ResponseWriter, addr, id string) {
	s.mu.Lock()
	err := os.Remove(filepath.Join(s.boxDir(addr), id+".msg"))
	s.mu.Unlock()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fail(w, http.StatusInternalServerError, "storage error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) Cleanup() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	cutoff := s.now().Add(-s.cfg.TTL)
	boxes, _ := os.ReadDir(s.cfg.DataDir)
	for _, b := range boxes {
		if !b.IsDir() || !mailbox.ValidAddr(b.Name()) {
			continue
		}
		dir := filepath.Join(s.cfg.DataDir, b.Name())
		files, _ := os.ReadDir(dir)
		left := 0
		for _, f := range files {
			info, err := f.Info()
			if err != nil || f.IsDir() {
				continue
			}

			if info.ModTime().Before(cutoff) {
				if os.Remove(filepath.Join(dir, f.Name())) == nil && strings.HasSuffix(f.Name(), ".msg") {
					removed++
				}
				continue
			}
			left++
		}
		if left == 0 {
			_ = os.Remove(dir)
		}
	}

	for h, win := range s.rates {
		if s.now().Sub(win.start) > 5*time.Minute {
			delete(s.rates, h)
		}
	}
	return removed
}
