package server

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"colab-web/internal/colab"
	"colab-web/internal/eventlog"
)

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	dirPath := r.URL.Query().Get("path")
	if dirPath == "" {
		dirPath = "/content"
	}
	detail := r.URL.Query().Get("detail") != "0"
	entries, err := s.colabSvc.ListFiles(r.Context(), session, dirPath, detail)
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    colab.NormalizeRemotePath(dirPath),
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
	content, err := s.colabSvc.ReadTextFile(r.Context(), session, remotePath)
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    colab.NormalizeRemotePath(remotePath),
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
	if err := s.colabSvc.WriteTextFile(r.Context(), session, body.Path, body.Content); err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.save_failed", "保存远端文件失败", colab.NormalizeRemotePath(body.Path)+" · "+extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	savedPath := colab.NormalizeRemotePath(body.Path)
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryFile, "file.saved", "已保存远端文件", savedPath, session, "", "files")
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
	destDir := colab.NormalizeRemotePath(r.FormValue("dir"))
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
		err = s.colabSvc.UploadFile(r.Context(), session, remotePath, cleanName, f)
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
	st, err := s.colabSvc.StatFile(r.Context(), session, remotePath)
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
	filename, size, rc, closeFn, err := s.colabSvc.OpenDownloadStream(r.Context(), session, remotePath)
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	defer closeFn()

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

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiFallback, escaped))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	if size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(http.StatusOK)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}

	buf := make([]byte, 64*1024)
	_, _ = io.CopyBuffer(w, rc, buf)
}

func (s *Server) handleSSHPoolStatus(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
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
	if s.jasna != nil {
		s.jasna.OnSSHDisconnected(session)
	}
	disconnected := false
	if s.sshPool != nil {
		disconnected = s.sshPool.Disconnect(session)
	}
	if disconnected {
		s.recordEvent(eventlog.LevelInfo, eventlog.CategoryDevice, "ssh.pool_disconnected", "已释放共享 SSH 隧道", "供 VS Code Remote-SSH 独占连接", session, "", "terminal")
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
	if err := s.colabSvc.MakeDir(r.Context(), session, body.Path); err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.mkdir_failed", "创建远端目录失败", colab.NormalizeRemotePath(body.Path)+" · "+extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	createdDir := colab.NormalizeRemotePath(body.Path)
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryFile, "file.mkdir", "已创建远端目录", createdDir, session, "", "files")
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
	if err := s.colabSvc.RemoveFile(r.Context(), session, remotePath); err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.delete_failed", "删除远端文件失败", colab.NormalizeRemotePath(remotePath)+" · "+extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	deletedPath := colab.NormalizeRemotePath(remotePath)
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryFile, "file.deleted", "已删除远端文件", deletedPath, session, "", "files")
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
	paths, err := s.colabSvc.MovePaths(r.Context(), session, sources, body.DestDir, body.NewName, body.Overwrite)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.move_failed", "移动/重命名文件失败", extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryFile, "file.moved", fmt.Sprintf("已移动/重命名 %d 项", len(paths)), strings.Join(paths, "\n"), session, "", "files")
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
	paths, err := s.colabSvc.CopyPaths(r.Context(), session, sources, body.DestDir, body.Overwrite)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.copy_failed", "复制文件失败", extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryFile, "file.copied", fmt.Sprintf("已复制 %d 项至 %s", len(paths), body.DestDir), strings.Join(paths, "\n"), session, "", "files")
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
	deleted, err := s.colabSvc.DeletePaths(r.Context(), session, body.Paths)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.batch_delete_failed", "批量删除远端文件失败", extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryFile, "file.batch_deleted", fmt.Sprintf("已批量删除 %d 个文件/目录", len(deleted)), strings.Join(deleted, "\n"), session, "", "files")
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
	dest, err := s.colabSvc.ExtractArchive(r.Context(), session, body.Path, body.DestDir)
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
	outPath, err := s.colabSvc.CompressPaths(r.Context(), session, body.Paths, body.OutputPath)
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
	if err := s.colabSvc.ChmodPath(r.Context(), session, body.Path, body.Mode); err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryFile, "file.chmod_failed", "修改文件权限失败", body.Path+" · "+extractErrDetail(err), session, "", "files")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryFile, "file.chmod", fmt.Sprintf("已修改权限 (%s)", body.Mode), body.Path, session, "", "files")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
