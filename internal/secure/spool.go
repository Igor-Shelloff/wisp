package secure

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
)

type Spool struct {
	file   *os.File
	block  bytes.Reader
	offset int64
}

const spoolBlock = 256 * 1024

func OpenSpool(path string, size int64) (*Spool, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	s := &Spool{file: f}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	var pos int64
	for pos < info.Size() && s.offset < size {
		var length uint32
		if err := binary.Read(f, binary.BigEndian, &length); err != nil || length == 0 || length > 2*spoolBlock || pos+4+int64(length) > info.Size() {
			break
		}
		pos += 4 + int64(length)
		if _, err = f.Seek(pos, io.SeekStart); err != nil {
			f.Close()
			return nil, err
		}
		s.offset += min(int64(spoolBlock), size-s.offset)
	}
	if pos != info.Size() {
		if err := f.Truncate(pos); err != nil {
			f.Close()
			return nil, err
		}
		if _, err = f.Seek(pos, io.SeekStart); err != nil {
			f.Close()
			return nil, err
		}
	}
	return s, nil
}

func (s *Spool) Offset() int64 { return s.offset }

func (s *Spool) Receive(src io.Reader, size int64) error {
	buf := make([]byte, spoolBlock)
	for s.offset < size {
		part := buf[:min(int64(len(buf)), size-s.offset)]
		if _, err := io.ReadFull(src, part); err != nil {
			return err
		}
		data, err := Encode(part)
		if err != nil {
			return err
		}
		if err = binary.Write(s.file, binary.BigEndian, uint32(len(data))); err != nil {
			return err
		}
		if _, err = s.file.Write(data); err != nil {
			return err
		}
		s.offset += int64(len(part))
	}
	_, err := s.file.Seek(0, io.SeekStart)
	return err
}

func (s *Spool) Read(p []byte) (int, error) {
	if s.block.Len() == 0 {
		var n uint32
		if err := binary.Read(s.file, binary.BigEndian, &n); err != nil {
			return 0, err
		}
		if n == 0 || n > 512*1024 {
			return 0, errors.New("invalid attachment block")
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(s.file, data); err != nil {
			return 0, err
		}
		block, _, err := Decode(data)
		if err != nil {
			return 0, err
		}
		s.block.Reset(block)
	}
	return s.block.Read(p)
}

func (s *Spool) Close() error { return s.file.Close() }
