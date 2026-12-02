package server

import (
	"fmt"
	"net/http"
	"strconv"

	"jasna-studio/internal/colab"
)

func (s *Server) handleListHistory(w http.ResponseWriter, r *http.Request) {
	list, err := colab.ListHistorySessions(s.store.ResolveColabConfigDir())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions": list,
	})
}

func (s *Server) handleGetHistory(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	eventType := r.URL.Query().Get("type")
	search := r.URL.Query().Get("q")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))

	events, err := colab.GetSessionHistory(s.store.ResolveColabConfigDir(), name, eventType, search, limit)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session": name,
		"events":  events,
	})
}

func (s *Server) handleExportHistory(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "ipynb"
	}
	eventType := r.URL.Query().Get("type")
	lines, _ := strconv.Atoi(r.URL.Query().Get("lines"))

	data, filename, err := s.colabSvc.ExportHistory(r.Context(), name, format, eventType, lines)
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}

	ct := "application/octet-stream"
	switch format {
	case "ipynb":
		ct = "application/x-ipynb+json"
	case "md":
		ct = "text/markdown; charset=utf-8"
	case "txt":
		ct = "text/plain; charset=utf-8"
	case "jsonl":
		ct = "application/x-ndjson"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
