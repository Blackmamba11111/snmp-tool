package api

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// maxStateBytes caps the persisted UI state document. Large WALK results and
// hundreds of trap events fit comfortably below this limit.
const maxStateBytes = 8 << 20

// The local HTTP server binds a random free port on every launch, so the page
// origin (scheme + host + port) changes between runs and browser localStorage
// cannot carry preferences across restarts. The front-end therefore posts its
// complete UI state here and the server mirrors it to a file under the user's
// config directory.

func (s *Server) loadStateLocked() []byte {
	if s.stateLoaded {
		return s.stateRaw
	}
	s.stateLoaded = true
	if s.StatePath == "" {
		return nil
	}
	b, err := os.ReadFile(s.StatePath)
	if err != nil || len(b) == 0 || len(b) > maxStateBytes || !json.Valid(b) {
		return nil
	}
	s.stateRaw = b
	return s.stateRaw
}

func (s *Server) handleGetState(w http.ResponseWriter, r *http.Request) {
	s.stateMu.Lock()
	raw := s.loadStateLocked()
	s.stateMu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if len(raw) == 0 {
		_, _ = w.Write([]byte("{}\n"))
		return
	}
	_, _ = w.Write(raw)
}

func (s *Server) handleSetState(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxStateBytes))
	if err != nil {
		badRequest(w, "状态数据过大或读取失败")
		return
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(body, &probe); err != nil || probe == nil {
		badRequest(w, "状态数据必须是 JSON 对象")
		return
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	s.stateLoaded = true
	s.stateRaw = body
	if s.StatePath != "" {
		if err := writeFileAtomic(s.StatePath, body); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存状态失败：" + err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bytes": len(body)})
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
