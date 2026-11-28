package server

// Stopping Product Studio from its own page: POST /api/host/stop. It passes the checks every
// state-changing request does (ServeHTTP: the session, this host's Origin, the CSRF token and a
// JSON body), answers 202 with {"stopping": true}, and then ends the host by the same path SIGTERM
// takes (Options.StopHost cancels the context run waits on), so every interview is ended first.

import (
	"bytes"
	"encoding/json"
	"net/http"

	"mach/studio/internal/engine"
)

func (s *Server) hostStop(w http.ResponseWriter, r *http.Request) {
	if s.opts.StopHost == nil {
		writeEnvelope(w, http.StatusServiceUnavailable, engine.Fail(engine.KindUnavailable,
			"Product Studio cannot be stopped from this page here. /mach-studio stop in Claude Code stops it."))
		return
	}
	body, ok := readBody(w, r, 1<<10)
	if !ok {
		return
	}
	if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 {
		var empty struct{}
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.DisallowUnknownFields()
		if dec.Decode(&empty) != nil || dec.More() {
			writeEnvelope(w, http.StatusBadRequest, engine.Fail(engine.KindInvalid, "Stopping Product Studio takes no inputs: send {}."))
			return
		}
	}
	writeEnvelope(w, http.StatusAccepted, engine.OKValue(map[string]any{"stopping": true}))
	if f, flushes := w.(http.Flusher); flushes {
		f.Flush()
	}
	s.opts.StopHost()
}
