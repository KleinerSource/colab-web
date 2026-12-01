package server

import (
	"crypto/subtle"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	"colab-web/internal/colab"
	"colab-web/internal/version"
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
	ver := s.colabSvc.GetVersion(r.Context())
	sshStatus := s.store.InspectSSHKeys()
	cfg := s.store.Get()
	enabledCount := 0
	for _, acc := range cfg.Accounts {
		if acc.Enabled {
			enabledCount++
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":                "ok",
		"app_version":           version.Version,
		"go_version":            runtime.Version(),
		"os":                    runtime.GOOS + "/" + runtime.GOARCH,
		"colab_found":           binErr == nil,
		"colab_bin":             bin,
		"cli_version":           ver.CLIVersion,
		"latest_version":        ver.LatestVersion,
		"auth_mode":             cfg.AuthMode,
		"ssh_ready":             sshStatus.Ready,
		"telegram_enabled":      cfg.Telegram.Enabled && cfg.Telegram.BotToken != "" && cfg.Telegram.ChatID != "",
		"account_count":         len(cfg.Accounts),
		"enabled_account_count": enabledCount,
		"default_account_id":    cfg.DefaultAccountID,
		"time":                  time.Now(),
	})
}

func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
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
