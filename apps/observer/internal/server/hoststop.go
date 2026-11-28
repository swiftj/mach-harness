package server

// Stopping the observer from the Factory Floor: POST /api/v1/host/stop. It passes every check a
// write does (ServeHTTP: the session, this host's Origin and the session's CSRF token, a JSON
// content type, a capped body), answers 202 with {"stopping": true}, and then ends the observer by
// the same path SIGTERM takes (Options.StopHost cancels the context run waits on).

import (
	"bytes"
	"encoding/json"
	"net/http"
)

// hostStopWords: what the page is told when this observer cannot be stopped from the page.
const hostStopWords = "The Factory Floor cannot be stopped from this page here. /mach floor stop in Claude Code stops it."

func (s *Server) hostStop(w http.ResponseWriter, r *http.Request) {
	if s.opts.StopHost == nil {
		writeJSON(w, http.StatusServiceUnavailable, fail(KindUnavailable, hostStopWords))
		return
	}
	raw, bad, status := readBody(w, r)
	if bad != nil {
		writeJSON(w, status, *bad)
		return
	}
	if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 {
		var empty struct{}
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.DisallowUnknownFields()
		if dec.Decode(&empty) != nil || dec.More() {
			writeJSON(w, http.StatusBadRequest, fail(KindInvalid, "Stopping the Factory Floor takes no inputs: send {}."))
			return
		}
	}
	writeJSON(w, http.StatusAccepted, ok(map[string]any{"stopping": true}))
	if f, isFlusher := w.(http.Flusher); isFlusher {
		f.Flush()
	}
	s.opts.StopHost()
}
