package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
)

const maxBodyBytes = 16 << 10

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("httpapi: write response", "err", err)
	}
}

// writeError sends {"error": code, "message": message}. The message never holds internal detail.
func writeError(w http.ResponseWriter, status int, code, message string) {
	body := map[string]any{"error": code}
	if message != "" {
		body["message"] = message
	}
	writeJSON(w, status, body)
}

// badBody answers 400 for a body that is missing, too large, has unknown fields or lacks a required field.
func badBody(w http.ResponseWriter) {
	writeError(w, http.StatusBadRequest, "bad_request", "Geçersiz istek gövdesi.")
}

// briefLimitMessage is the 400 text for a brief with a wrong length. limit is the package constant.
func briefLimitMessage(limit int) string {
	return fmt.Sprintf("Brief 1 ile %d karakter arasında olmalı.", limit)
}

// startEventStream sends the headers of a server-sent event response and flushes them.
func startEventStream(w http.ResponseWriter, flusher http.Flusher) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
}

// decodeBody reads one JSON object. It limits the size and rejects unknown fields and trailing data.
func decodeBody(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON value")
	}
	return nil
}
