package main

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"wisp/internal/transfer"
)

func (a *App) AttachmentPreview(id string) string {
	m, ok := a.store.GetMessage(id)
	if !ok || !m.IsFile {
		return ""
	}
	switch strings.ToLower(filepath.Ext(m.FileName)) {
	case ".png", ".gif", ".jpg", ".jpeg", ".webp":
	default:
		return ""
	}
	f, size, err := a.store.OpenAttachment(m)
	if err != nil {
		return ""
	}
	defer f.Close()
	const limit = 5 << 20
	if size > limit {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != size {
		return ""
	}
	kind := http.DetectContentType(data)
	switch kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return ""
	}
	return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)
}

func (a *App) ExportAttachment(id string) error {
	m, ok := a.store.GetMessage(id)
	if !ok || !m.IsFile {
		return errors.New("attachment unavailable")
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{Title: a.dt("Сохранить копию", "Save a copy"), DefaultFilename: transfer.SafeFileName(m.FileName)})
	if err != nil || path == "" {
		return err
	}
	if rel, err := filepath.Rel(configDir(), path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return errors.New("choose a location outside the Wisp profile")
	}
	f, size, err := a.store.OpenAttachment(m)
	if err != nil {
		return err
	}
	defer f.Close()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".wisp-export-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, f)
	if err == nil && n != size {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		err = tmp.Sync()
	}
	err = errors.Join(err, tmp.Close())
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
