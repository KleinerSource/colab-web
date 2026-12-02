package server

import (
	"crypto/subtle"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/version"
)

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	required := s.authToken != ""
	authenticated := !required
	if required {
		provided := extractToken(r)
		authenticated = subtle.ConstantTimeCompare([]byte(provided), []byte(s.authToken)) == 1
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"required":      required,
		"authenticated": authenticated,
	})
}

func (s *Server) handleAuthVerify(w http.ResponseWriter, r *http.Request) {
	if s.authToken == "" {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": true})
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求体", "")
		return
	}
	if subtle.ConstantTimeCompare([]byte(body.Token), []byte(s.authToken)) != 1 {
		writeError(w, http.StatusUnauthorized, "访问令牌不正确", "")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "colab_web_token",
		Value:    body.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	bin, binErr := s.store.ResolveColabBin()
	var ver colab.VersionInfo
	if s.colabSvc != nil && s.store.IsColabEnabled() && binErr == nil {
		ver = s.colabSvc.GetVersion(r.Context())
	}
	sshStatus := s.store.InspectSSHKeys()
	cfg := s.store.Get()
	enabledCount := 0
	for _, acc := range cfg.Accounts {
		if acc.Enabled {
			enabledCount++
		}
	}
	enabledSSHCount := 0
	for _, n := range cfg.SSHNodes {
		if n.Enabled {
			enabledSSHCount++
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":                "ok",
		"product_name":          "Jasna Studio",
		"app_version":           version.Version,
		"go_version":            runtime.Version(),
		"os":                    runtime.GOOS + "/" + runtime.GOARCH,
		"colab_enabled":         s.store.IsColabEnabled(),
		"colab_found":           binErr == nil,
		"colab_bin":             bin,
		"cli_version":           ver.CLIVersion,
		"latest_version":        ver.LatestVersion,
		"local_node_enabled":    cfg.LocalNode.Enabled,
		"local_node_supported":  runtime.GOOS == "linux",
		"ssh_node_count":        len(cfg.SSHNodes),
		"enabled_ssh_count":     enabledSSHCount,
		"auth_mode":             cfg.AuthMode,
		"ssh_ready":             sshStatus.Ready,
		"telegram_enabled":      cfg.Telegram.Enabled && cfg.Telegram.BotToken != "" && cfg.Telegram.ChatID != "",
		"account_count":             len(cfg.Accounts),
		"enabled_account_count":     enabledCount,
		"colab_ready_account_count": s.countReadyColabAccounts(),
		"default_account_id":        cfg.DefaultAccountID,
		"time":                  time.Now(),
	})
}

func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	if s.store != nil && !s.store.IsColabEnabled() {
		writeJSON(w, http.StatusOK, colab.UsageInfo{
			Raw: "Colab 扩展未启用",
		})
		return
	}
	if _, binErr := s.store.ResolveColabBin(); binErr != nil {
		writeJSON(w, http.StatusOK, colab.UsageInfo{
			Raw: "未检测到 colab-cli，当前仅使用本地/私有服务器算力节点",
		})
		return
	}
	force := r.URL.Query().Get("force") == "1"
	accountID := strings.TrimSpace(r.URL.Query().Get("account"))
	var (
		usage colab.UsageInfo
		err   error
	)
	if accountID != "" && accountID != "all" {
		usage, err = s.colabSvc.GetUsageForAccount(r.Context(), accountID, force)
	} else {
		usage, err = s.colabSvc.GetUsageWithOptions(r.Context(), force)
	}
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, usage)
}

func (s *Server) handleWhoAmI(w http.ResponseWriter, r *http.Request) {
	if s.store != nil && !s.store.IsColabEnabled() {
		if r.URL.Query().Get("all") == "1" {
			writeJSON(w, http.StatusOK, map[string]any{"accounts": []any{}})
			return
		}
		writeJSON(w, http.StatusOK, colab.WhoAmIInfo{
			Healthy: false,
			Error:   "Colab 扩展未启用",
		})
		return
	}
	if _, binErr := s.store.ResolveColabBin(); binErr != nil {
		if r.URL.Query().Get("all") == "1" {
			writeJSON(w, http.StatusOK, map[string]any{"accounts": []any{}})
			return
		}
		writeJSON(w, http.StatusOK, colab.WhoAmIInfo{
			Healthy: false,
			Error:   "未检测到 colab-cli",
		})
		return
	}
	force := r.URL.Query().Get("force") == "1"
	if r.URL.Query().Get("all") == "1" {
		list := s.colabSvc.WhoAmIAll(r.Context(), force)
		writeJSON(w, http.StatusOK, map[string]any{"accounts": list})
		return
	}
	accountID := strings.TrimSpace(r.URL.Query().Get("account"))
	info := s.colabSvc.WhoAmIForAccount(r.Context(), accountID, force)
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	ver, err := s.colabSvc.CheckUpdate(r.Context())
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, ver)
}

func (s *Server) handleSystemLogs(w http.ResponseWriter, r *http.Request) {
	lines, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	if lines <= 0 || lines > 2000 {
		lines = 200
	}
	search := r.URL.Query().Get("q")
	logs, err := colab.ReadColabLog(s.store.ResolveColabConfigDir(), lines, search)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"lines": logs,
		"count": len(logs),
	})
}
