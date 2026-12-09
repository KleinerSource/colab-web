package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/filesvc"
	"jasna-studio/internal/jasna"
	"jasna-studio/internal/jobs"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/notify"
	"jasna-studio/internal/sshpool"
	"jasna-studio/internal/telemetry"
	"jasna-studio/internal/terminal"
	"jasna-studio/internal/transport"
	"jasna-studio/internal/webui"
)

// Server wires all HTTP, SSE, WebSocket, and embedded SPA endpoints.
type Server struct {
	logger    *slog.Logger
	store     *config.Store
	colabSvc  *colab.Service
	nodeReg   *nodes.Registry
	transport *transport.Executor
	fileSvc   *filesvc.Service
	jobs      *jobs.Manager
	telemetry *telemetry.Collector
	terminal  *terminal.Bridge
	notifier  *notify.TelegramNotifier
	jasna     *jasna.Manager
	sshPool   *sshpool.Pool
	oauth     *colab.OAuthFlowManager
	eventLog        *eventlog.Store
	eventsHub       *globalEventHub
	jobActivityMu       sync.Mutex
	lastJobActivity     map[string]string
	autoReleaseMu       sync.Mutex
	autoReleasing       map[string]struct{}
	autoReleaseCooldown map[string]time.Time
	authToken           string
	mux             *http.ServeMux
}

// Options configures a Server instance.
type Options struct {
	Logger    *slog.Logger
	Store     *config.Store
	ColabSvc  *colab.Service
	NodeReg   *nodes.Registry
	Transport *transport.Executor
	FileSvc   *filesvc.Service
	Jobs      *jobs.Manager
	Telemetry *telemetry.Collector
	Terminal  *terminal.Bridge
	Notifier  *notify.TelegramNotifier
	Jasna     *jasna.Manager
	SSHPool   *sshpool.Pool
	OAuth     *colab.OAuthFlowManager
	EventLog  *eventlog.Store
	AuthToken string
	UIHandler http.Handler
}

// New constructs the HTTP Server and registers all routes on Go 1.27 ServeMux.
func New(opts Options) *Server {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	ui := opts.UIHandler
	if ui == nil {
		ui = webui.Handler()
	}
	oauthMgr := opts.OAuth
	if oauthMgr == nil && opts.Store != nil {
		oauthMgr = colab.NewOAuthFlowManager(opts.Store)
	}
	evtLog := opts.EventLog
	if evtLog == nil {
		evtLog = eventlog.NewStore("", 500)
	}

	s := &Server{
		logger:          logger,
		store:           opts.Store,
		colabSvc:        opts.ColabSvc,
		nodeReg:         opts.NodeReg,
		transport:       opts.Transport,
		fileSvc:         opts.FileSvc,
		jobs:            opts.Jobs,
		telemetry:       opts.Telemetry,
		terminal:        opts.Terminal,
		notifier:        opts.Notifier,
		jasna:           opts.Jasna,
		sshPool:         opts.SSHPool,
		oauth:           oauthMgr,
		eventLog:        evtLog,
		eventsHub:           newGlobalEventHub(),
		lastJobActivity:     make(map[string]string),
		autoReleasing:       make(map[string]struct{}),
		autoReleaseCooldown: make(map[string]time.Time),
		authToken:           opts.AuthToken,
		mux:             http.NewServeMux(),
	}
	s.bindEventHooks()
	s.registerRoutes(ui)
	return s
}

// Handler returns the full middleware-wrapped HTTP handler.
func (s *Server) Handler() http.Handler {
	h := authMiddleware(s.authToken, s.mux)
	h = loggingMiddleware(s.logger, h)
	h = recoveryMiddleware(s.logger, s.eventLog, h)
	return h
}

func (s *Server) registerRoutes(ui http.Handler) {
	// Auth
	s.mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /api/auth/verify", s.handleAuthVerify)

	// System & diagnostics
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/usage", s.handleUsage)
	s.mux.HandleFunc("GET /api/whoami", s.handleWhoAmI)
	s.mux.HandleFunc("POST /api/update/check", s.handleCheckUpdate)
	s.mux.HandleFunc("GET /api/system/logs", s.handleSystemLogs)
	s.mux.HandleFunc("GET /api/logs", s.handleListLogs)
	s.mux.HandleFunc("POST /api/logs/read", s.handleMarkLogsRead)
	s.mux.HandleFunc("DELETE /api/logs", s.handleClearLogs)
	s.mux.HandleFunc("GET /api/logs/export", s.handleExportLogs)
	s.mux.HandleFunc("GET /api/events/stream", s.handleGlobalEventsStream)

	// Multi-account management
	s.mux.HandleFunc("GET /api/accounts", s.handleListAccounts)
	s.mux.HandleFunc("POST /api/accounts", s.handleCreateAccount)
	s.mux.HandleFunc("POST /api/accounts/oauth/start", s.handleStartAccountOAuth)
	s.mux.HandleFunc("POST /api/accounts/oauth/exchange", s.handleExchangeAccountOAuth)
	s.mux.HandleFunc("PUT /api/accounts/{id}", s.handleUpdateAccount)
	s.mux.HandleFunc("DELETE /api/accounts/{id}", s.handleDeleteAccount)
	s.mux.HandleFunc("POST /api/accounts/{id}/default", s.handleSetDefaultAccount)
	s.mux.HandleFunc("POST /api/accounts/{id}/refresh", s.handleRefreshAccount)
	s.mux.HandleFunc("POST /api/accounts/{id}/test-proxy", s.handleTestAccountProxy)

	// Compute nodes (local Linux GPU, remote private SSH servers, and optional Colab nodes)
	s.mux.HandleFunc("GET /api/nodes", s.handleListNodes)
	s.mux.HandleFunc("GET /api/nodes/local", s.handleGetLocalNode)
	s.mux.HandleFunc("PUT /api/nodes/local", s.handleUpdateLocalNode)
	s.mux.HandleFunc("GET /api/nodes/ssh", s.handleListSSHNodes)
	s.mux.HandleFunc("POST /api/nodes/ssh", s.handleCreateSSHNode)
	s.mux.HandleFunc("PUT /api/nodes/ssh/{id}", s.handleUpdateSSHNode)
	s.mux.HandleFunc("DELETE /api/nodes/ssh/{id}", s.handleDeleteSSHNode)
	s.mux.HandleFunc("POST /api/nodes/ssh/test", s.handleTestSSHNode)
	s.mux.HandleFunc("POST /api/nodes/ssh/{id}/test", s.handleTestSSHNodeByID)
	s.mux.HandleFunc("POST /api/nodes/ssh/{id}/install-key", s.handleInstallSSHNodeKey)
	s.mux.HandleFunc("GET /api/nodes/{name}/jasna/preflight", s.handleJasnaPreflight)

	// Sessions / Devices
	s.mux.HandleFunc("GET /api/sessions", s.handleListSessions)
	s.mux.HandleFunc("POST /api/sessions", s.handleCreateSession)
	s.mux.HandleFunc("POST /api/sessions/stop-idle", s.handleStopIdleSessions)
	s.mux.HandleFunc("POST /api/sessions/orphan/adopt", s.handleAdoptOrphanSession)
	s.mux.HandleFunc("POST /api/sessions/orphan/stop", s.handleStopOrphanSession)
	s.mux.HandleFunc("GET /api/sessions/{name}/status", s.handleSessionStatus)
	s.mux.HandleFunc("POST /api/sessions/{name}/stop", s.handleStopSession)
	s.mux.HandleFunc("POST /api/sessions/{name}/restart-kernel", s.handleRestartKernel)
	s.mux.HandleFunc("GET /api/sessions/{name}/url", s.handleSessionURL)
	s.mux.HandleFunc("GET /api/sessions/{name}/telemetry", s.handleSessionTelemetry)
	s.mux.HandleFunc("GET /api/sessions/{name}/ssh-config", s.handleSessionSSHConfig)
	s.mux.HandleFunc("GET /api/sessions/{name}/ssh-pool", s.handleSSHPoolStatus)
	s.mux.HandleFunc("POST /api/sessions/{name}/ssh-pool/disconnect", s.handleSSHPoolDisconnect)
	s.mux.HandleFunc("GET /api/sessions/{name}/packages", s.handleListPackages)
	s.mux.HandleFunc("POST /api/sessions/{name}/packages/install", s.handleInstallPackages)
	s.mux.HandleFunc("POST /api/sessions/{name}/drivemount-guide", s.handleDriveMountGuide)
	s.mux.HandleFunc("POST /api/sessions/{name}/drivemount/start", s.handleDriveMountStart)
	s.mux.HandleFunc("GET /api/sessions/{name}/drivemount/status", s.handleDriveMountStatus)
	s.mux.HandleFunc("POST /api/sessions/{name}/drivemount/confirm", s.handleDriveMountConfirm)
	s.mux.HandleFunc("POST /api/sessions/{name}/drivemount/cancel", s.handleDriveMountCancel)

	// Code execution & background jobs
	s.mux.HandleFunc("POST /api/sessions/{name}/exec", s.handleExecJob)
	s.mux.HandleFunc("GET /api/jobs", s.handleListJobs)
	s.mux.HandleFunc("GET /api/jobs/{id}", s.handleGetJob)
	s.mux.HandleFunc("GET /api/jobs/{id}/stream", s.handleStreamJob)
	s.mux.HandleFunc("POST /api/jobs/{id}/retry-now", s.handleRetryNowJob)
	s.mux.HandleFunc("POST /api/jobs/{id}/cancel", s.handleCancelJob)
	s.mux.HandleFunc("GET /api/jobs/{id}/artifacts/{file}", s.handleJobArtifact)

	// Remote files & online editor
	s.mux.HandleFunc("GET /api/sessions/{name}/files", s.handleListFiles)
	s.mux.HandleFunc("GET /api/sessions/{name}/files/content", s.handleReadFileContent)
	s.mux.HandleFunc("PUT /api/sessions/{name}/files/content", s.handleWriteFileContent)
	s.mux.HandleFunc("POST /api/sessions/{name}/files/upload", s.handleUploadFiles)
	s.mux.HandleFunc("GET /api/sessions/{name}/files/stat", s.handleStatFile)
	s.mux.HandleFunc("GET /api/sessions/{name}/files/download", s.handleDownloadFile)
	s.mux.HandleFunc("POST /api/sessions/{name}/files/mkdir", s.handleMakeDir)
	s.mux.HandleFunc("POST /api/sessions/{name}/files/move", s.handleMoveFiles)
	s.mux.HandleFunc("POST /api/sessions/{name}/files/copy", s.handleCopyFiles)
	s.mux.HandleFunc("POST /api/sessions/{name}/files/delete", s.handleBatchDeleteFiles)
	s.mux.HandleFunc("DELETE /api/sessions/{name}/files", s.handleDeleteFile)
	s.mux.HandleFunc("POST /api/sessions/{name}/files/extract", s.handleExtractArchive)
	s.mux.HandleFunc("POST /api/sessions/{name}/files/compress", s.handleCompressFiles)
	s.mux.HandleFunc("POST /api/sessions/{name}/files/chmod", s.handleChmodFile)

	// Jasna LTX deployment, task orchestration, and telemetry
	s.mux.HandleFunc("GET /api/jasna/config", s.handleGetJasnaConfig)
	s.mux.HandleFunc("PUT /api/jasna/config", s.handleUpdateJasnaConfig)
	s.mux.HandleFunc("GET /api/jasna/nodes/readiness", s.handleJasnaNodesReadiness)
	s.mux.HandleFunc("POST /api/jasna/nodes/batch-deploy", s.handleBatchDeployNodes)
	s.mux.HandleFunc("POST /api/jasna/nodes/dispatch-state", s.handleSetJasnaNodeDispatchState)
	s.mux.HandleFunc("GET /api/jasna/tasks", s.handleListManagedTasks)
	s.mux.HandleFunc("POST /api/jasna/tasks", s.handlePublishManagedTasks)
	s.mux.HandleFunc("POST /api/jasna/tasks/reorder", s.handleReorderManagedTasks)
	s.mux.HandleFunc("GET /api/jasna/tasks/{id}", s.handleGetManagedTask)
	s.mux.HandleFunc("PATCH /api/jasna/tasks/{id}", s.handleUpdateManagedTask)
	s.mux.HandleFunc("POST /api/jasna/tasks/{id}/pause", s.handlePauseManagedTask)
	s.mux.HandleFunc("POST /api/jasna/tasks/{id}/resume-queue", s.handleUnpauseManagedTask)
	s.mux.HandleFunc("POST /api/jasna/tasks/{id}/dispatch-now", s.handleDispatchNowManagedTask)
	s.mux.HandleFunc("POST /api/jasna/tasks/{id}/cancel", s.handleCancelManagedTask)
	s.mux.HandleFunc("POST /api/jasna/tasks/{id}/retry", s.handleRetryManagedTask)
	s.mux.HandleFunc("POST /api/jasna/tasks/{id}/retry-upload", s.handleRetryUploadManagedTask)
	s.mux.HandleFunc("POST /api/jasna/tasks/{id}/confirm", s.handleConfirmManagedTask)
	s.mux.HandleFunc("GET /api/jasna/tasks/{id}/logs", s.handleManagedTaskLogs)
	s.mux.HandleFunc("GET /api/jasna/tasks/{id}/logs/stream", s.handleManagedTaskLogsStream)
	s.mux.HandleFunc("DELETE /api/jasna/tasks/{id}", s.handleDeleteManagedTask)
	s.mux.HandleFunc("GET /api/sessions/{name}/jasna/overview", s.handleJasnaOverview)
	s.mux.HandleFunc("GET /api/sessions/{name}/jasna/config", s.handleGetSessionJasnaConfig)
	s.mux.HandleFunc("PUT /api/sessions/{name}/jasna/config", s.handleUpdateSessionJasnaConfig)
	s.mux.HandleFunc("GET /api/sessions/{name}/jasna/stream", s.handleJasnaStream)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/deploy", s.handleJasnaDeploy)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/deploy/cancel", s.handleJasnaCancelDeploy)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/upgrade-worker", s.handleJasnaUpgradeWorker)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/activate", s.handleJasnaActivate)
	s.mux.HandleFunc("DELETE /api/sessions/{name}/jasna/keys/{keyId}", s.handleDeactivateNodeJasnaKey)
	s.mux.HandleFunc("GET /api/jasna/keys", s.handleListJasnaKeys)
	s.mux.HandleFunc("POST /api/jasna/keys", s.handleCreateJasnaKey)
	s.mux.HandleFunc("PUT /api/jasna/keys/{id}", s.handleUpdateJasnaKey)
	s.mux.HandleFunc("DELETE /api/jasna/keys/{id}", s.handleDeleteJasnaKey)
	s.mux.HandleFunc("POST /api/jasna/keys/batch-activate", s.handleBatchActivateJasnaKeys)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/test-upload", s.handleJasnaTestUpload)
	s.mux.HandleFunc("GET /api/sessions/{name}/jasna/rclone/config", s.handleJasnaRcloneConfig)
	s.mux.HandleFunc("PUT /api/sessions/{name}/jasna/rclone/config", s.handleSaveJasnaRcloneConfig)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/rclone/ensure", s.handleEnsureJasnaRclone)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/rclone/remotes", s.handleUpsertJasnaRcloneRemote)
	s.mux.HandleFunc("DELETE /api/sessions/{name}/jasna/rclone/remotes/{remote}", s.handleDeleteJasnaRcloneRemote)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/rclone/oauth/start", s.handleStartJasnaRcloneOAuth)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/rclone/oauth/complete", s.handleCompleteJasnaRcloneOAuth)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/rclone/oauth/cancel", s.handleCancelJasnaRcloneOAuth)
	s.mux.HandleFunc("POST /api/jasna/rclone/render-section", s.handleRenderJasnaRcloneSection)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/rclone/test", s.handleTestJasnaRcloneRemote)
	s.mux.HandleFunc("GET /api/sessions/{name}/jasna/rclone/about", s.handleJasnaRcloneAbout)
	s.mux.HandleFunc("GET /api/sessions/{name}/jasna/rclone/files", s.handleJasnaRcloneFiles)
	s.mux.HandleFunc("DELETE /api/sessions/{name}/jasna/rclone/files", s.handleJasnaRcloneDelete)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/rclone/mkdir", s.handleJasnaRcloneMkdir)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/rclone/rename", s.handleJasnaRcloneRename)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/rclone/delete", s.handleJasnaRcloneBatchDelete)
	s.mux.HandleFunc("GET /api/sessions/{name}/jasna/rclone/transfers", s.handleListRcloneTransfers)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/rclone/transfers", s.handleSubmitRcloneTransfer)
	s.mux.HandleFunc("DELETE /api/sessions/{name}/jasna/rclone/transfers", s.handleClearRcloneTransfers)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/rclone/transfers/{transferId}/cancel", s.handleCancelRcloneTransfer)
	s.mux.HandleFunc("DELETE /api/sessions/{name}/jasna/rclone/transfers/{transferId}", s.handleDeleteRcloneTransfer)
	s.mux.HandleFunc("GET /api/sessions/{name}/jasna/rclone/transfers/{transferId}/logs", s.handleRcloneTransferLogs)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/tasks/reorder", s.handleJasnaReorderTasks)
	s.mux.HandleFunc("GET /api/sessions/{name}/jasna/tasks/{taskId}/logs", s.handleJasnaTaskLogs)
	s.mux.HandleFunc("GET /api/sessions/{name}/jasna/tasks/{taskId}/logs/stream", s.handleJasnaTaskLogsStream)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/tasks/{taskId}/confirm", s.handleJasnaConfirmTask)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/tasks/{taskId}/start", s.handleJasnaStartTask)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/tasks/{taskId}/cancel", s.handleJasnaCancelTask)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/tasks/{taskId}/resume", s.handleJasnaResumeTask)
	s.mux.HandleFunc("POST /api/sessions/{name}/jasna/tasks/{taskId}/retry-upload", s.handleJasnaRetryUpload)
	s.mux.HandleFunc("DELETE /api/sessions/{name}/jasna/tasks/{taskId}", s.handleJasnaDeleteTask)
	s.mux.HandleFunc("DELETE /api/sessions/{name}/jasna/tmux/{tabId}", s.handleJasnaKillTmuxSession)
	s.mux.HandleFunc("GET /api/sessions/{name}/downloads", s.handleListDownloads)
	s.mux.HandleFunc("POST /api/sessions/{name}/downloads", s.handleSubmitDownload)
	s.mux.HandleFunc("GET /api/sessions/{name}/downloads/{batchId}/logs", s.handleDownloadLogs)
	s.mux.HandleFunc("GET /api/sessions/{name}/downloads/{batchId}/logs/stream", s.handleDownloadLogsStream)
	s.mux.HandleFunc("POST /api/sessions/{name}/downloads/{batchId}/cancel", s.handleCancelDownload)
	s.mux.HandleFunc("DELETE /api/sessions/{name}/downloads/{batchId}", s.handleDeleteDownload)

	// History & export
	s.mux.HandleFunc("GET /api/history", s.handleListHistory)
	s.mux.HandleFunc("GET /api/history/{name}", s.handleGetHistory)
	s.mux.HandleFunc("GET /api/history/{name}/export", s.handleExportHistory)

	// Settings & SSH keys
	s.mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /api/settings", s.handleUpdateSettings)
	s.mux.HandleFunc("GET /api/settings/ssh-keys", s.handleListSSHKeys)
	s.mux.HandleFunc("POST /api/settings/ssh-keys/generate", s.handleGenerateSSHKey)
	s.mux.HandleFunc("POST /api/settings/test-proxy", s.handleTestProxy)
	s.mux.HandleFunc("POST /api/settings/telegram/test", s.handleTestTelegram)
	s.mux.HandleFunc("POST /api/settings/telegram/detect-chats", s.handleDetectTelegramChats)
	s.mux.HandleFunc("GET /api/settings/telegram/records", s.handleTelegramRecords)

	// WebSocket interactive SSH terminal
	s.mux.HandleFunc("GET /ws/terminal/{name}", s.handleTerminalWS)

	// Embedded SPA frontend
	s.mux.Handle("/", ui)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, msg, hint string) {
	payload := map[string]string{
		"error": msg,
	}
	if hint != "" {
		payload["hint"] = hint
	}
	writeJSON(w, status, payload)
}

func writeCLIError(w http.ResponseWriter, status int, err error) {
	var cliErr *colab.CLIError
	if errors.As(err, &cliErr) {
		msg := cliErr.Stderr
		if msg == "" {
			msg = cliErr.Stdout
		}
		if msg == "" {
			msg = cliErr.Error()
		}
		writeError(w, status, msg, cliErr.Hint)
		return
	}
	writeError(w, status, err.Error(), "")
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4*1024*1024))
	return dec.Decode(dst)
}
