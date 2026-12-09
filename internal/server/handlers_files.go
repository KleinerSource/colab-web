package server

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/nodes"
)

func normalizeServerFilePath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		return path.Clean(trimmed)
	}
	return colab.NormalizeRemotePath(trimmed)
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	dirPath := r.URL.Query().Get("path")
	if strings.TrimSpace(dirPath) == "" {
		if s.fileSvc != nil {
			dirPath = s.fileSvc.DefaultWorkDir(r.Context(), session)
		} else {
			dirPath = "/content"
		}
	}
	detail := r.URL.Query().Get("detail") != "0"
	var (
		entries []colab.FileEntry
		err     error
	)
	if s.fileSvc != nil {
		entries, err = s.fileSvc.ListFiles(r.Context(), session, dirPath, detail)
	} else {
		entries, err = s.colabSvc.ListFiles(r.Context(), session, dirPath, detail)
	}
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    normalizeServerFilePath(dirPath),
		"entries": entries,
	})
}

func (s *Server) handleReadFileContent(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	remotePath := r.URL.Query().Get("path")
	if strings.TrimSpace(remotePath) == "" {
		writeError(w, http.StatusBadRequest, "缺少 path 参数", "")
		return
	}
	var (
		content string
		err     error
	)
	if s.fileSvc != nil {
		content, err = s.fileSvc.ReadTextFile(r.Context(), session, remotePath)
	} else {
		content, err = s.colabSvc.ReadTextFile(r.Context(), session, remotePath)
	}
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    normalizeServerFilePath(remotePath),
		"content": content,
	})
}

func (s *Server) handleWriteFileContent(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	var body struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的保存请求", "")
		return
	}
	if strings.TrimSpace(body.Path) == "" {
		writeError(w, http.StatusBadRequest, "缺少文件路径", "")
		return
	}
	var err error
	if s.fileSvc != nil {
		err = s.fileSvc.WriteTextFile(r.Context(), session, body.Path, body.Content)
	} else {
		err = s.colabSvc.WriteTextFile(r.Context(), session, body.Path, body.Content)
	}
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.save_failed", "保存远端文件失败", normalizeServerFilePath(body.Path)+" · "+extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	savedPath := normalizeServerFilePath(body.Path)
	writeJSON(w, http.StatusOK, map[string]any{
		"saved": savedPath,
	})
}

func (s *Server) handleUploadFiles(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	if err := r.ParseMultipartForm(128 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "解析上传文件失败: "+err.Error(), "")
		return
	}
	rawDir := strings.TrimSpace(r.FormValue("dir"))
	if rawDir == "" && s.fileSvc != nil {
		rawDir = s.fileSvc.DefaultWorkDir(r.Context(), session)
	}
	destDir := normalizeServerFilePath(rawDir)
	files := r.MultipartForm.File["files"]
	if len(files) == 0 {
		files = r.MultipartForm.File["file"]
	}
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "未选择要上传的文件", "")
		return
	}

	uploaded := make([]string, 0, len(files))
	for _, hdr := range files {
		f, err := hdr.Open()
		if err != nil {
			writeError(w, http.StatusBadRequest, "打开上传文件失败: "+err.Error(), "")
			return
		}
		cleanName := path.Base(strings.ReplaceAll(hdr.Filename, "\\", "/"))
		remotePath := path.Join(destDir, cleanName)
		if s.fileSvc != nil {
			err = s.fileSvc.UploadFile(r.Context(), session, remotePath, cleanName, f)
		} else {
			err = s.colabSvc.UploadFile(r.Context(), session, remotePath, cleanName, f)
		}
		f.Close()
		if err != nil {
			s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.upload_failed", "上传文件到设备失败", remotePath+" · "+extractErrDetail(err), session, "", "files")
			writeCLIError(w, http.StatusBadGateway, err)
			return
		}
		uploaded = append(uploaded, remotePath)
	}

	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryFile, "file.uploaded", fmt.Sprintf("已上传 %d 个文件至 %s", len(uploaded), destDir), strings.Join(uploaded, "\n"), session, "", "files")
	writeJSON(w, http.StatusOK, map[string]any{
		"uploaded": uploaded,
	})
}

func (s *Server) handleStatFile(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	remotePath := r.URL.Query().Get("path")
	if strings.TrimSpace(remotePath) == "" {
		writeError(w, http.StatusBadRequest, "缺少 path 参数", "")
		return
	}
	var (
		st  colab.FileStat
		err error
	)
	if s.fileSvc != nil {
		st, err = s.fileSvc.StatFile(r.Context(), session, remotePath)
	} else {
		st, err = s.colabSvc.StatFile(r.Context(), session, remotePath)
	}
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	remotePath := r.URL.Query().Get("path")
	if strings.TrimSpace(remotePath) == "" {
		writeError(w, http.StatusBadRequest, "缺少 path 参数", "")
		return
	}
	archiveZip := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("archive")), "zip")
	var (
		filename string
		size     int64
		rc       io.ReadCloser
		closeFn  func()
		err      error
	)
	if archiveZip {
		if s.fileSvc != nil {
			filename, size, rc, closeFn, err = s.fileSvc.OpenDownloadZipStream(r.Context(), session, remotePath)
		} else {
			filename, size, rc, closeFn, err = s.colabSvc.OpenDownloadZipStream(r.Context(), session, remotePath)
		}
	} else {
		if s.fileSvc != nil {
			filename, size, rc, closeFn, err = s.fileSvc.OpenDownloadStream(r.Context(), session, remotePath)
		} else {
			filename, size, rc, closeFn, err = s.colabSvc.OpenDownloadStream(r.Context(), session, remotePath)
		}
	}
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	defer closeFn()

	// Peek the first chunk before committing HTTP 200 so permission errors,
	// vanished files, or remote stream startup failures return a proper JSON error.
	buf := make([]byte, 64*1024)
	var (
		firstN   int
		firstErr error
	)
	for range 8 {
		firstN, firstErr = rc.Read(buf)
		if firstN > 0 || firstErr != nil {
			break
		}
	}
	if firstErr != nil && firstErr != io.EOF {
		if r.Context().Err() != nil {
			return
		}
		writeCLIError(w, http.StatusBadGateway, firstErr)
		return
	}

	asciiFallback := strings.Map(func(r rune) rune {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' {
			return r
		}
		return '_'
	}, filename)
	if strings.TrimSpace(asciiFallback) == "" {
		asciiFallback = "download.bin"
	}
	escaped := url.PathEscape(filename)

	// Stream via chunked transfer (omitting Content-Length) so actively appended
	// or rotated files (e.g. live logs) never fail with ErrContentLength /
	// ERR_CONTENT_LENGTH_MISMATCH when size changes after stat.
	if archiveZip {
		w.Header().Set("Content-Type", "application/zip")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiFallback, escaped))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	if size >= 0 {
		w.Header().Set("X-File-Size", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	if firstN > 0 {
		if _, wErr := w.Write(buf[:firstN]); wErr != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
	if firstErr == io.EOF {
		return
	}

	for {
		n, rErr := rc.Read(buf)
		if n > 0 {
			if _, wErr := w.Write(buf[:n]); wErr != nil {
				return
			}
		}
		if rErr == io.EOF {
			return
		}
		if rErr != nil {
			if r.Context().Err() != nil {
				return
			}
			s.logger.Warn("file download stream aborted mid-transfer",
				"session", session,
				"path", remotePath,
				"err", rErr,
			)
			panic(http.ErrAbortHandler)
		}
	}
}

func (s *Server) handleSSHPoolStatus(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	if nk, err := nodes.ParseNodeKey(session); err == nil && nk.Provider != nodes.ProviderColab {
		writeJSON(w, http.StatusOK, map[string]any{
			"session":          session,
			"active":           false,
			"active_channels":  0,
			"idle_timeout_sec": 0,
		})
		return
	}
	if s.transport != nil {
		writeJSON(w, http.StatusOK, s.transport.Status(session))
		return
	}
	if s.sshPool == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"session":          session,
			"active":           false,
			"active_channels":  0,
			"idle_timeout_sec": 90,
		})
		return
	}
	writeJSON(w, http.StatusOK, s.sshPool.Status(session))
}

func (s *Server) handleSSHPoolDisconnect(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	if nk, err := nodes.ParseNodeKey(session); err == nil && nk.Provider != nodes.ProviderColab {
		writeJSON(w, http.StatusOK, map[string]any{
			"session":      session,
			"disconnected": false,
		})
		return
	}
	if s.jasna != nil {
		s.jasna.OnSSHDisconnected(session)
	}
	disconnected := false
	if s.transport != nil {
		disconnected = s.transport.Disconnect(session)
	} else if s.sshPool != nil {
		disconnected = s.sshPool.Disconnect(session)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session":      session,
		"disconnected": disconnected,
	})
}

func (s *Server) handleMakeDir(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	var body struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求体", "")
		return
	}
	if strings.TrimSpace(body.Path) == "" {
		writeError(w, http.StatusBadRequest, "缺少目录路径", "")
		return
	}
	var err error
	if s.fileSvc != nil {
		err = s.fileSvc.MakeDir(r.Context(), session, body.Path)
	} else {
		err = s.colabSvc.MakeDir(r.Context(), session, body.Path)
	}
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.mkdir_failed", "创建远端目录失败", normalizeServerFilePath(body.Path)+" · "+extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	createdDir := normalizeServerFilePath(body.Path)
	writeJSON(w, http.StatusOK, map[string]any{
		"created": createdDir,
	})
}

func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	remotePath := r.URL.Query().Get("path")
	if strings.TrimSpace(remotePath) == "" {
		writeError(w, http.StatusBadRequest, "缺少 path 参数", "")
		return
	}
	var err error
	if s.fileSvc != nil {
		err = s.fileSvc.RemoveFile(r.Context(), session, remotePath)
	} else {
		err = s.colabSvc.RemoveFile(r.Context(), session, remotePath)
	}
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.delete_failed", "删除远端文件失败", normalizeServerFilePath(remotePath)+" · "+extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	deletedPath := normalizeServerFilePath(remotePath)
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": deletedPath,
	})
}

func (s *Server) handleMoveFiles(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	var body struct {
		Sources   []string `json:"sources"`
		Source    string   `json:"source"`
		DestDir   string   `json:"dest_dir"`
		NewName   string   `json:"new_name"`
		Overwrite bool     `json:"overwrite"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的移动/重命名请求体", "")
		return
	}
	sources := body.Sources
	if len(sources) == 0 && strings.TrimSpace(body.Source) != "" {
		sources = []string{body.Source}
	}
	var (
		paths []string
		err   error
	)
	if s.fileSvc != nil {
		paths, err = s.fileSvc.MovePaths(r.Context(), session, sources, body.DestDir, body.NewName, body.Overwrite)
	} else {
		paths, err = s.colabSvc.MovePaths(r.Context(), session, sources, body.DestDir, body.NewName, body.Overwrite)
	}
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.move_failed", "移动/重命名文件失败", extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"paths": paths})
}

func (s *Server) handleCopyFiles(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	var body struct {
		Sources   []string `json:"sources"`
		Source    string   `json:"source"`
		DestDir   string   `json:"dest_dir"`
		Overwrite bool     `json:"overwrite"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的复制请求体", "")
		return
	}
	sources := body.Sources
	if len(sources) == 0 && strings.TrimSpace(body.Source) != "" {
		sources = []string{body.Source}
	}
	var (
		paths []string
		err   error
	)
	if s.fileSvc != nil {
		paths, err = s.fileSvc.CopyPaths(r.Context(), session, sources, body.DestDir, body.Overwrite)
	} else {
		paths, err = s.colabSvc.CopyPaths(r.Context(), session, sources, body.DestDir, body.Overwrite)
	}
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.copy_failed", "复制文件失败", extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"paths": paths})
}

func (s *Server) handleBatchDeleteFiles(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	var body struct {
		Paths []string `json:"paths"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的批量删除请求体", "")
		return
	}
	var (
		deleted []string
		err     error
	)
	if s.fileSvc != nil {
		deleted, err = s.fileSvc.DeletePaths(r.Context(), session, body.Paths)
	} else {
		deleted, err = s.colabSvc.DeletePaths(r.Context(), session, body.Paths)
	}
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.batch_delete_failed", "批量删除远端文件失败", extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (s *Server) handleExtractArchive(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	var body struct {
		Path    string `json:"path"`
		DestDir string `json:"dest_dir"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的解压请求体", "")
		return
	}
	var (
		dest string
		err  error
	)
	if s.fileSvc != nil {
		dest, err = s.fileSvc.ExtractArchive(r.Context(), session, body.Path, body.DestDir)
	} else {
		dest, err = s.colabSvc.ExtractArchive(r.Context(), session, body.Path, body.DestDir)
	}
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.extract_failed", "解压归档失败", body.Path+" · "+extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryFile, "file.extracted", "归档解压完成", body.Path+" -> "+dest, session, "", "files")
	writeJSON(w, http.StatusOK, map[string]any{"dest_dir": dest})
}

func (s *Server) handleCompressFiles(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	var body struct {
		Paths      []string `json:"paths"`
		OutputPath string   `json:"output_path"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的打包请求体", "")
		return
	}
	var (
		outPath string
		err     error
	)
	if s.fileSvc != nil {
		outPath, err = s.fileSvc.CompressPaths(r.Context(), session, body.Paths, body.OutputPath)
	} else {
		outPath, err = s.colabSvc.CompressPaths(r.Context(), session, body.Paths, body.OutputPath)
	}
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.compress_failed", "打包压缩文件失败", extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryFile, "file.compressed", fmt.Sprintf("已打包 %d 项为归档", len(body.Paths)), outPath, session, "", "files")
	writeJSON(w, http.StatusOK, map[string]any{"output_path": outPath})
}

func (s *Server) handleChmodFile(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	var body struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的权限修改请求体", "")
		return
	}
	var err error
	if s.fileSvc != nil {
		err = s.fileSvc.ChmodPath(r.Context(), session, body.Path, body.Mode)
	} else {
		err = s.colabSvc.ChmodPath(r.Context(), session, body.Path, body.Mode)
	}
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.chmod_failed", "修改文件权限失败", body.Path+" · "+extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
