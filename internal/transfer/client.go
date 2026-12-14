package transfer

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"time"

	"wisp/internal/e2e"
	"wisp/internal/trust"
)

const ioTimeout = 30 * time.Second

type Dialer func(context.Context, string, string) (net.Conn, error)

func (dial Dialer) dialSecure(ip string, port int, expectedPeerID, myID string, keys *e2e.KeyPair, knownPeers *e2e.KnownPeers) (*e2e.SecureConn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rawConn, err := dial(ctx, "tcp", fmt.Sprintf("%s:%d", ip, port))
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	secure, err := e2e.ClientHandshake(rawConn, keys, knownPeers, expectedPeerID, myID)
	if err != nil {
		rawConn.Close()
		return nil, fmt.Errorf("handshake: %w", err)
	}
	return secure, nil
}

func sendAndWaitAck(secure *e2e.SecureConn, hdr Header) error {
	_ = secure.SetDeadline(time.Now().Add(ioTimeout))
	hdrBytes, _ := json.Marshal(hdr)
	if _, err := secure.Write(append(hdrBytes, '\n')); err != nil {
		return fmt.Errorf("send: %w", err)
	}

	r := bufio.NewReader(secure)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("read ack: %w", err)
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return fmt.Errorf("parse ack: %w", err)
	}
	if resp.Status != "done" && resp.Status != "accept" {
		return fmt.Errorf("peer rejected: %s", resp.Reason)
	}
	return nil
}

func (dial Dialer) SendMessage(ip string, port int, expectedPeerID, myID, myName, msgID string, ts int64, content, replyToID, replyToText string, keys *e2e.KeyPair, knownPeers *e2e.KnownPeers) error {
	secure, err := dial.dialSecure(ip, port, expectedPeerID, myID, keys, knownPeers)
	if err != nil {
		return err
	}
	defer secure.Close()

	hdr := Header{
		Type:        "chat",
		Content:     content,
		MessageID:   msgID,
		Timestamp:   ts,
		SenderName:  myName,
		ReplyToID:   replyToID,
		ReplyToText: replyToText,
	}
	return sendAndWaitAck(secure, hdr)
}

func (dial Dialer) SendHeader(ip string, port int, expectedPeerID, myID string, hdr Header, keys *e2e.KeyPair, knownPeers *e2e.KnownPeers) error {
	secure, err := dial.dialSecure(ip, port, expectedPeerID, myID, keys, knownPeers)
	if err != nil {
		return err
	}
	defer secure.Close()
	return sendAndWaitAck(secure, hdr)
}

func (dial Dialer) SendReadReceipt(ip string, port int, expectedPeerID, myID string, msgIDs []string, keys *e2e.KeyPair, knownPeers *e2e.KnownPeers) error {
	secure, err := dial.dialSecure(ip, port, expectedPeerID, myID, keys, knownPeers)
	if err != nil {
		return err
	}
	defer secure.Close()

	hdr := Header{
		Type:       "read_receipt",
		ReadMsgIDs: msgIDs,
	}
	return sendAndWaitAck(secure, hdr)
}

func (dial Dialer) SendAttestation(ip string, port int, expectedPeerID, myID string, att trust.Attestation, keys *e2e.KeyPair, knownPeers *e2e.KnownPeers) error {
	secure, err := dial.dialSecure(ip, port, expectedPeerID, myID, keys, knownPeers)
	if err != nil {
		return err
	}
	defer secure.Close()

	hdr := Header{Type: "attest", Attestation: &att, MessageID: "attest", Timestamp: time.Now().Unix()}
	return sendAndWaitAck(secure, hdr)
}

func (dial Dialer) SendDeleteChat(ip string, port int, expectedPeerID, myID string, keys *e2e.KeyPair, knownPeers *e2e.KnownPeers) error {
	secure, err := dial.dialSecure(ip, port, expectedPeerID, myID, keys, knownPeers)
	if err != nil {
		return err
	}
	defer secure.Close()

	hdr := Header{Type: "delete_chat", MessageID: "del", Timestamp: time.Now().Unix()}
	return sendAndWaitAck(secure, hdr)
}

func (dial Dialer) SendFile(ip string, port int, expectedPeerID, myID string, hdr Header, f io.Reader, keys *e2e.KeyPair, knownPeers *e2e.KnownPeers, progress func(int64, int64)) error {
	secure, err := dial.dialSecure(ip, port, expectedPeerID, myID, keys, knownPeers)
	if err != nil {
		return err
	}
	defer secure.Close()

	_ = secure.SetDeadline(time.Now().Add(ioTimeout))
	hdrBytes, _ := json.Marshal(hdr)
	if _, err := secure.Write(append(hdrBytes, '\n')); err != nil {
		return fmt.Errorf("send header: %w", err)
	}

	r := bufio.NewReader(secure)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return fmt.Errorf("parse response: %w", err)
	}
	if resp.Status != "accept" {
		return fmt.Errorf("rejected: %s", resp.Reason)
	}

	if resp.Offset < 0 || resp.Offset > hdr.Size || resp.Offset > 0 && hdr.SHA256 == "" {
		return fmt.Errorf("invalid file offset")
	}
	if _, err := io.CopyN(io.Discard, f, resp.Offset); err != nil {
		return err
	}
	buf := make([]byte, 64*1024)
	sent := resp.Offset
	for {
		n, err := f.Read(buf)
		if n > 0 {

			_ = secure.SetDeadline(time.Now().Add(fileIdleTimeout))
			if _, werr := secure.Write(buf[:n]); werr != nil {
				return fmt.Errorf("write: %w", werr)
			}
			sent += int64(n)
			if progress != nil {
				progress(sent, hdr.Size)
			}
		}
		if err == io.EOF {
			if sent != hdr.Size {
				return io.ErrUnexpectedEOF
			}
			break
		}
		if err != nil {
			return fmt.Errorf("read file: %w", err)
		}
	}

	_ = secure.SetDeadline(time.Now().Add(fileIdleTimeout))
	line, err = r.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("read final ack: %w", err)
	}
	var finalResp Response
	if err := json.Unmarshal(line, &finalResp); err != nil {
		return fmt.Errorf("parse final ack: %w", err)
	}
	if finalResp.Status != "done" {
		return fmt.Errorf("peer reported: %s", finalResp.Reason)
	}
	return nil
}
