package server

import (
	"net/http"
	"strconv"

	"colab-web/internal/jasna"
)

func (s *Server) handleListDownloads(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	force := r.URL.Query().Get("force") == "1"
	batches, err := s.jasna.ListDownloadBatchesWithOptions(r.Context(), session, force)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"downloads": batches})
}

func (s *Server) handleSubmitDownload(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req jasna.SubmitDownloadRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的批量下载请求体", "")
		return
	}
	batch, err := s.jasna.SubmitDownloadBatch(r.Context(), session, req)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"batch": batch})
}

func (s *Server) handleDownloadLogs(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	batchID := r.PathValue("batchId")
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	logs, err := s.jasna.GetDownloadLogs(r.Context(), session, batchID, tail)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, logs)
}

func (s *Server) handleCancelDownload(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	batchID := r.PathValue("batchId")
	if err := s.jasna.CancelDownloadBatch(r.Context(), session, batchID); err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": batchID})
}

func (s *Server) handleDeleteDownload(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	batchID := r.PathValue("batchId")
	if err := s.jasna.DeleteDownloadBatch(r.Context(), session, batchID); err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": batchID})
}
