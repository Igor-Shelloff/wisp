package transfer

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/tun/netstack"
	"wisp/internal/e2e"
	securepkg "wisp/internal/secure"
	"wisp/internal/trust"
)

const (
	headerTimeout = 30 * time.Second

	fileIdleTimeout = 60 * time.Second

	maxHeaderLine = 1 << 20

	MaxFileSize int64 = 4 << 30
)

func DefaultSaveDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads", "Wisp")
}

func IsInSaveDir(p string) bool {
	if p == "" {
		return false
	}
	dir := filepath.Clean(filepath.Dir(p))
	want := filepath.Clean(DefaultSaveDir())
	if runtime.GOOS == "windows" {
		return strings.EqualFold(dir, want)
	}
	return dir == want
}

type Server struct {
	listener     net.Listener
	port         int
	log          func(string)
	onFile       func(peerID string, hdr Header, body io.Reader) bool
	onChat       func(peerID string, hdr Header) bool
	onDeleteChat func(peerID string)
	onRead       func(peerID string, msgIDs []string)
	onAttest     func(peerID string, att *trust.Attestation)
	groupMu      sync.RWMutex
	onGroup      func(peerID string, hdr Header) bool
	saveDir      string
	keys         *e2e.KeyPair
	knownPeers   *e2e.KnownPeers
	myID         string
}

func NewServer(
	network *netstack.Net,
	bindIP, myID, saveDir string,
	keys *e2e.KeyPair, knownPeers *e2e.KnownPeers,
	logFn func(string),
	onFile func(peerID string, hdr Header, body io.Reader) bool,
	onChat func(peerID string, hdr Header) bool,
	onDeleteChat func(peerID string),
	onRead func(peerID string, msgIDs []string),
	onAttest func(peerID string, att *trust.Attestation),
) (*Server, error) {
	if bindIP == "" {
		return nil, fmt.Errorf("bindIP required")
	}
	ln, err := network.ListenTCP(&net.TCPAddr{IP: net.ParseIP(bindIP)})
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", bindIP, err)
	}

	if err := os.MkdirAll(saveDir, 0700); err != nil {
		ln.Close()
		return nil, err
	}

	s := &Server{
		listener:     ln,
		port:         ln.Addr().(*net.TCPAddr).Port,
		log:          logFn,
		onFile:       onFile,
		onChat:       onChat,
		onDeleteChat: onDeleteChat,
		onRead:       onRead,
		onAttest:     onAttest,
		saveDir:      saveDir,
		keys:         keys,
		knownPeers:   knownPeers,
		myID:         myID,
	}
	go s.acceptLoop()
	return s, nil
}

func (s *Server) SetGroupHandler(fn func(peerID string, hdr Header) bool) {
	s.groupMu.Lock()
	s.onGroup = fn
	s.groupMu.Unlock()
}

func (s *Server) Port() int    { return s.port }
func (s *Server) Close() error { return s.listener.Close() }

func (s *Server) acceptLoop() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func reply(secure *e2e.SecureConn, resp Response) error {
	data, _ := json.Marshal(resp)
	_ = secure.SetWriteDeadline(time.Now().Add(headerTimeout))
	_, err := secure.Write(append(data, '\n'))
	return err
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	remote := conn.RemoteAddr().String()

	secure, peerID, err := e2e.ServerHandshake(conn, s.keys, s.knownPeers, s.myID)
	if err != nil {
		s.log(fmt.Sprintf("handshake failed from %s: %v", remote, err))
		return
	}
	defer secure.Close()

	_ = secure.SetReadDeadline(time.Now().Add(headerTimeout))
	r := bufio.NewReaderSize(secure, maxHeaderLine)
	line, err := r.ReadSlice('\n')
	if err != nil {
		return
	}
	var hdr Header
	if err := json.Unmarshal(line, &hdr); err != nil {
		return
	}
	if hdr.Size < 0 {
		return
	}

	switch hdr.Type {
	case "read_receipt":
		_ = reply(secure, Response{Status: "done"})
		if s.onRead != nil {
			s.onRead(peerID, hdr.ReadMsgIDs)
		}

	case "delete_chat":
		_ = reply(secure, Response{Status: "done"})
		if s.onDeleteChat != nil {
			s.onDeleteChat(peerID)
		}

	case "chat":
		if s.onChat == nil || !s.onChat(peerID, hdr) {
			_ = reply(secure, Response{Status: "error", Reason: "message not committed"})
			return
		}
		_ = reply(secure, Response{Status: "done"})

	case "group_update", "group_leave", "channel_update", "delete", "notice_ack", "reaction", "typing":
		s.groupMu.RLock()
		fn := s.onGroup
		s.groupMu.RUnlock()
		if fn == nil || !fn(peerID, hdr) {
			_ = reply(secure, Response{Status: "error"})
			return
		}
		_ = reply(secure, Response{Status: "done"})

	case "attest":
		_ = reply(secure, Response{Status: "done"})
		if s.onAttest != nil && hdr.Attestation != nil {
			s.onAttest(peerID, hdr.Attestation)
		}

	case "file":
		s.handleFile(secure, r, peerID, hdr)
	}
}

var activeTransfers sync.Map

func (s *Server) handleFile(secure *e2e.SecureConn, r *bufio.Reader, peerID string, hdr Header) {
	if hdr.Size > MaxFileSize {
		_ = reply(secure, Response{Status: "error", Reason: "file too large"})
		return
	}

	if hdr.MessageID == "" || len(hdr.MessageID) > 64 {
		_ = reply(secure, Response{Status: "error", Reason: "invalid message ID"})
		return
	}
	if hdr.SHA256 != "" {
		if sum, err := hex.DecodeString(hdr.SHA256); err != nil || len(sum) != sha256.Size {
			return
		}
	}
	identity, _ := json.Marshal([]any{peerID, hdr.GroupID, hdr.MessageID, hdr.Size, hdr.SHA256})
	path := filepath.Join(s.saveDir, fmt.Sprintf(".incoming-%x", sha256.Sum256(identity)))

	done := make(chan struct{})
	if current, busy := activeTransfers.LoadOrStore(path, done); busy {
		select {
		case <-current.(chan struct{}):
			if _, busy = activeTransfers.LoadOrStore(path, done); busy {
				return
			}
		case <-time.After(3 * time.Second):
			_ = reply(secure, Response{Status: "error", Reason: "transfer still active"})
			return
		}
	}
	defer close(done)
	defer activeTransfers.Delete(path)
	if hdr.SHA256 == "" {
		_ = os.Remove(path)
	}
	spool, err := securepkg.OpenSpool(path, hdr.Size)
	if err != nil {
		_ = reply(secure, Response{Status: "error", Reason: "cannot stage attachment"})
		return
	}
	closeSpool := func(discard bool) {
		_ = spool.Close()
		if discard {
			_ = os.Remove(path)
		}
	}
	if err := reply(secure, Response{Status: "accept", Offset: spool.Offset()}); err != nil {
		closeSpool(hdr.SHA256 == "")
		return
	}
	stream := &idleReader{r, secure}
	if err := spool.Receive(stream, hdr.Size); err != nil {
		closeSpool(hdr.SHA256 == "")
		_ = reply(secure, Response{Status: "error", Reason: "receive failed"})
		return
	}
	accepted := s.onFile != nil && s.onFile(peerID, hdr, spool)
	closeSpool(true)
	if !accepted {
		_ = reply(secure, Response{Status: "error", Reason: "file not committed"})
		return
	}
	_ = reply(secure, Response{Status: "done"})
}

type idleReader struct {
	r    io.Reader
	conn *e2e.SecureConn
}

func (r *idleReader) Read(p []byte) (int, error) {
	_ = r.conn.SetReadDeadline(time.Now().Add(fileIdleTimeout))
	return r.r.Read(p)
}

func SafeFileName(name string) string {
	if name = sanitizeName(name); name != "" {
		return name
	}
	return "attachment.bin"
}

var reservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

func sanitizeName(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "/" || name == "." || name == ".." {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 32 || r == 127:
			continue
		case strings.ContainsRune(`<>:"/\|?*`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), " .")
	if out == "" {
		return ""
	}
	if r := []rune(out); len(r) > 150 {
		out = string(r[:150])
	}
	if reservedNames[strings.ToUpper(strings.TrimSuffix(out, filepath.Ext(out)))] {
		out = "_" + out
	}
	return out
}

func SaveFile(name string, data []byte) (string, error) {
	return saveFileIn(DefaultSaveDir(), name, data)
}

func saveFileIn(dir, name string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	safe := sanitizeName(name)
	if safe == "" {
		safe = "received.bin"
	}
	f, path, err := createUnique(dir, safe)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func createUnique(dir, name string) (*os.File, string, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 0; i < 10000; i++ {
		var candidate string
		if i == 0 {
			candidate = filepath.Join(dir, name)
		} else {
			candidate = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		}
		f, err := os.OpenFile(candidate, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return f, candidate, nil
		}
		if !os.IsExist(err) {
			return nil, "", err
		}
	}
	return nil, "", fmt.Errorf("no unique name")
}
