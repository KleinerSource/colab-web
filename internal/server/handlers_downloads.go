package server

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"colab-web/internal/eventlog"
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
	res, err := s.jasna.SubmitDownloadBatchWithMeta(r.Context(), session, req)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryDownload, "download.submit_failed", "提交批量视频下载失败", extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	title := fmt.Sprintf("已提交批量下载 (%d 条)", res.AddedCount)
	if res.Merged {
		title = fmt.Sprintf("已追加 %d 条下载链接至活跃队列", res.AddedCount)
	}
	detail := "保存目录: " + res.Batch.TargetDir
	if res.SkippedDuplicates > 0 {
		detail += fmt.Sprintf("，自动跳过 %d 条重复链接", res.SkippedDuplicates)
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryDownload, "download.submitted", title, detail, session, res.Batch.ID, "files")
	writeJSON(w, http.StatusAccepted, map[string]any{
		"batch":              &res.Batch,
		"merged":             res.Merged,
		"added_count":        res.AddedCount,
		"skipped_duplicates": res.SkippedDuplicates,
	})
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

func (s *Server) handleDownloadLogsStream(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	batchID := r.PathValue("batchId")
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	ch, err := s.jasna.SubscribeDownloadLogs(r.Context(), session, batchID, tail)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}

	flusher, ok := initSSEWriter(w)
	if !ok {
		return
	}

	pingTicker := time.NewTicker(15 * time.Second)
	defer pingTicker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case evt, open := <-ch:
			if !open {
				return
			}
			switch evt.Type {
			case "logs":
				if evt.DownloadLogs != nil {
					if !writeSSEEvent(w, flusher, "logs", evt.DownloadLogs) {
						return
					}
				}
			case "done":
				if evt.DownloadLogs != nil {
					_ = writeSSEEvent(w, flusher, "done", evt.DownloadLogs)
				}
				return
			case "error":
				if !writeSSEEvent(w, flusher, "error", map[string]string{"error": evt.Error}) {
					return
				}
			}
		case <-pingTicker.C:
			if !writeSSEPing(w, flusher) {
				return
			}
		}
	}
}

func (s *Server) handleCancelDownload(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	batchID := r.PathValue("batchId")
	if err := s.jasna.CancelDownloadBatch(r.Context(), session, batchID); err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryDownload, "download.cancel_failed", "取消批量下载失败", extractErrDetail(err), session, batchID, "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelWarning, eventlog.CategoryDownload, "download.cancelled", fmt.Sprintf("已取消批量下载 (%s)", batchID), "", session, batchID, "files")
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": batchID})
}

func (s *Server) handleDeleteDownload(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	batchID := r.PathValue("batchId")
	if err := s.jasna.DeleteDownloadBatch(r.Context(), session, batchID); err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryDownload, "download.delete_failed", "删除下载记录失败", extractErrDetail(err), session, batchID, "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryDownload, "download.deleted", fmt.Sprintf("已删除批量下载记录 (%s)", batchID), "", session, batchID, "files")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": batchID})
}
