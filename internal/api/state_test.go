package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStateRoundTripAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "state.json")
	srv := &Server{StatePath: path}
	h := srv.Handler()

	// fresh state -> empty object
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "{}" {
		t.Fatalf("fresh GET /api/state = %d %q", rec.Code, rec.Body.String())
	}

	doc := `{"version":1,"prefs":{"host":"10.0.0.9","version":"v3"},"session":{"tab":"recv","oids":"sysDescr","results":{"vars":[{"oid":"1.3.6.1.2.1.1.1.0","value":"x"}]}}}`
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/state", strings.NewReader(doc)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/state = %d %s", rec.Code, rec.Body.String())
	}
	if info, err := os.Stat(path); err != nil || info.Size() != int64(len(doc)) {
		t.Fatalf("state file not written: %v", err)
	}
	if mode := fileMode(t, path); mode != 0o600 {
		t.Fatalf("state file mode = %o, want 600", mode)
	}

	// same server returns the stored document verbatim
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != doc {
		t.Fatalf("GET /api/state = %q", rec.Body.String())
	}

	// a brand-new server (next app launch) restores the same document
	srv2 := &Server{StatePath: path}
	rec = httptest.NewRecorder()
	srv2.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != doc {
		t.Fatalf("restored GET /api/state = %q", rec.Body.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("restored state is not JSON: %v", err)
	}
}

func TestStateMemoryOnlyAndRejectsBadPayloads(t *testing.T) {
	srv := &Server{} // no StatePath: memory only
	h := srv.Handler()

	for _, body := range []string{"not json", `[1,2,3]`, `null`, `"str"`} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/state", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST %q = %d, want 400", body, rec.Code)
		}
	}

	doc := `{"prefs":{"host":"h"},"session":{"tab":"send"}}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/state", strings.NewReader(doc)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST valid = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if strings.TrimSpace(rec.Body.String()) != doc {
		t.Fatalf("memory-only GET = %q", rec.Body.String())
	}

	// corrupt file on disk is ignored instead of breaking the UI
	bad := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(bad, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	(&Server{StatePath: bad}).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if strings.TrimSpace(rec.Body.String()) != "{}" {
		t.Fatalf("corrupt state GET = %q, want {}", rec.Body.String())
	}
}

func fileMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}
