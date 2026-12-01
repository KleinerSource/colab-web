package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"colab-web/internal/jobs"
)

func (s *Server) handleExecJob(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	var params jobs.ExecParams
	params.Session = session
	params.TimeoutSec = 30
	params.CapturePlot = true

	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "解析上传文件失败: "+err.Error(), "")
			return
		}
		params.Code = r.FormValue("code")
		if tStr := r.FormValue("timeout_sec"); tStr != "" {
			if v, err := strconv.ParseFloat(tStr, 64); err == nil {
				params.TimeoutSec = v
			}
		}
		if cp := r.FormValue("capture_plot"); cp != "" {
			params.CapturePlot = cp == "1" || cp == "true"
		}
		if envRaw := r.FormValue("env"); envRaw != "" {
			_ = json.Unmarshal([]byte(envRaw), &params.Env)
		}
		file, hdr, err := r.FormFile("file")
		if err == nil {
			defer file.Close()
			data, readErr := io.ReadAll(io.LimitReader(file, 32<<20))
			if readErr != nil {
				writeError(w, http.StatusBadRequest, "读取上传文件失败", "")
				return
			}
			params.FileBytes = data
			params.Filename = hdr.Filename
		}
	} else {
		if err := decodeJSON(r, &params); err != nil {
			writeError(w, http.StatusBadRequest, "无效的执行请求体", "")
			return
		}
		params.Session = session
	}

	job, err := s.jobs.StartExec(params)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job})
}

func (s *Server) handleRunJob(w http.ResponseWriter, r *http.Request) {
	var params jobs.RunParams
	params.TimeoutSec = 60

	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "解析上传表单失败: "+err.Error(), "")
			return
		}
		params.Session = r.FormValue("session")
		params.GPU = r.FormValue("gpu")
		params.TPU = r.FormValue("tpu")
		params.HighMem = r.FormValue("high_mem") == "1" || r.FormValue("high_mem") == "true"
		params.Keep = r.FormValue("keep") == "1" || r.FormValue("keep") == "true"
		params.Code = r.FormValue("code")
		if tStr := r.FormValue("timeout_sec"); tStr != "" {
			if v, err := strconv.ParseFloat(tStr, 64); err == nil {
				params.TimeoutSec = v
			}
		}
		if envRaw := r.FormValue("env"); envRaw != "" {
			_ = json.Unmarshal([]byte(envRaw), &params.Env)
		}
		if argsRaw := r.FormValue("script_args"); argsRaw != "" {
			_ = json.Unmarshal([]byte(argsRaw), &params.ScriptArgs)
		}
		file, hdr, err := r.FormFile("file")
		if err == nil {
			defer file.Close()
			data, readErr := io.ReadAll(io.LimitReader(file, 32<<20))
			if readErr != nil {
				writeError(w, http.StatusBadRequest, "读取上传脚本失败", "")
				return
			}
			params.FileBytes = data
			params.Filename = hdr.Filename
		}
	} else {
		if err := decodeJSON(r, &params); err != nil {
			writeError(w, http.StatusBadRequest, "无效的任务请求体", "")
			return
		}
	}

	job, err := s.jobs.StartRun(params)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job})
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"jobs": s.jobs.List(),
	})
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	detail, ok := s.jobs.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "任务不存在", "")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.jobs.Cancel(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": id})
}

func (s *Server) handleRetryNowJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.jobs.RetryNow(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"retried": id})
}

func (s *Server) handleStreamJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	afterSeq, _ := strconv.Atoi(r.URL.Query().Get("after"))

	sub, ok := s.jobs.Subscribe(r.Context(), id, afterSeq)
	if !ok {
		writeError(w, http.StatusNotFound, "任务不存在", "")
		return
	}
	defer sub.Unsub()

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "当前响应不支持流式推送", "")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	sendEvent := func(event string, payload any) {
		b, _ := json.Marshal(payload)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		flusher.Flush()
	}

	sendEvent("status", sub.InitialStatus)
	for _, line := range sub.Backlog {
		sendEvent("log", line)
	}

	linesCh := sub.Lines
	statusesCh := sub.Statuses

	for {
		select {
		case <-r.Context().Done():
			return
		case line, open := <-linesCh:
			if !open {
				linesCh = nil
				if detail, exists := s.jobs.Get(id); exists {
					sendEvent("done", detail.Job)
				}
				return
			}
			sendEvent("log", line)
		case st, open := <-statusesCh:
			if !open {
				statusesCh = nil
				continue
			}
			sendEvent("status", st)
		case <-sub.Done:
			if linesCh != nil {
				for line := range linesCh {
					sendEvent("log", line)
				}
			}
			if detail, exists := s.jobs.Get(id); exists {
				sendEvent("done", detail.Job)
			}
			return
		}
	}
}

func (s *Server) handleJobArtifact(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	file := r.PathValue("file")

	diskPath, contentType, ok := s.jobs.ArtifactPath(id, file)
	if !ok {
		writeError(w, http.StatusNotFound, "产物文件不存在", "")
		return
	}
	data, err := os.ReadFile(diskPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "无法读取产物文件", "")
		return
	}
	w.Header().Set("Content-Type", contentType)
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", file))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
