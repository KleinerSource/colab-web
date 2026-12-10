package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/filesvc"
	"jasna-studio/internal/jasna"
	"jasna-studio/internal/jobs"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/notify"
	"jasna-studio/internal/server"
	"jasna-studio/internal/sshpool"
	"jasna-studio/internal/telemetry"
	"jasna-studio/internal/terminal"
	"jasna-studio/internal/transport"
	"jasna-studio/internal/version"
	"jasna-studio/internal/webui"
)

func main() {
	defaultToken := os.Getenv("JASNA_STUDIO_TOKEN")
	if defaultToken == "" {
		defaultToken = os.Getenv("COLAB_WEB_TOKEN")
	}
	var (
		addr      = flag.String("addr", "127.0.0.1:8787", "HTTP listen address")
		token     = flag.String("token", defaultToken, "Optional access token (or JASNA_STUDIO_TOKEN / COLAB_WEB_TOKEN env)")
		dataDir   = flag.String("data-dir", os.Getenv("JASNA_STUDIO_DATA_DIR"), "Override local data storage directory (default: <project>/data)")
		colabBin  = flag.String("colab-bin", "", "Override colab CLI binary path")
		authMode  = flag.String("auth", "", "Override global --auth mode (oauth2 or adc)")
		cfgPath   = flag.String("config", "", "Override --config session state JSON path")
		openUI    = flag.Bool("open", false, "Open web console in system browser on startup")
		showVer   = flag.Bool("version", false, "Print jasna-studio version and exit")
	)
	flag.Parse()
	if *showVer {
		fmt.Printf("jasna-studio v%s\n", version.Version)
		return
	}
	configureConsoleMode()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	customStorePath := ""
	if trimmedDataDir := strings.TrimSpace(*dataDir); trimmedDataDir != "" {
		customStorePath = filepath.Join(config.ExpandPath(trimmedDataDir), "config.json")
	}
	store, err := config.NewStore(customStorePath, config.AppOverrides{
		ColabBin:          *colabBin,
		AuthMode:          *authMode,
		SessionConfigPath: *cfgPath,
	})
	if err != nil {
		logger.Error("failed to initialize config store", "err", err)
		os.Exit(1)
	}
	defer store.Close()
	logger.Info("storage directory initialized", "data_dir", store.ConfigDir())

	for _, acc := range store.ListAccounts() {
		if acc.AuthType != config.AuthTypeOAuthManaged {
			continue
		}
		credPath := store.ResolveAccountCredentialsPath(acc.ID)
		if credPath == "" {
			continue
		}
		changed, sanitizeErr := colab.SanitizeAuthorizedUserCredentialsFile(credPath)
		if sanitizeErr != nil {
			logger.Warn("failed to sanitize managed credentials file", "account_id", acc.ID, "err", sanitizeErr)
		} else if changed {
			logger.Info("sanitized legacy scopes field from managed credentials file", "account_id", acc.ID)
		}
	}

	runner := colab.NewExecRunner(store)
	sshPool := sshpool.NewPool(runner, store)
	defer sshPool.Shutdown()

	execTransport := transport.NewExecutor(sshPool, store)

	svc := colab.NewService(runner, store)
	svc.SetSSHExecutor(sshPool)
	defer svc.Shutdown()

	nodeReg := nodes.NewRegistry(store, svc)
	nodeReg.SetProbeFunc(execTransport.ProbeNode)
	defer nodeReg.Shutdown()

	fileSvc := filesvc.NewService(svc, execTransport, nodeReg, store)

	jobMgr, err := jobs.NewManager(runner, "")
	if err != nil {
		logger.Error("failed to initialize job manager", "err", err)
		os.Exit(1)
	}
	jobMgr.SetStore(store)
	defer jobMgr.Shutdown()

	eventLog := eventlog.NewStore(filepath.Join(store.ConfigDir(), "event-logs.json"), 1000)
	defer eventLog.Shutdown()

	addEvent := func(entry eventlog.Entry) {
		eventLog.Add(enrichLogEntry(store, entry))
	}

	notifier := notify.NewTelegramNotifier(store, logger)
	defer notifier.Shutdown()
	notifier.SetRecordHook(func(rec notify.NotificationRecord) {
		if rec.Success {
			return
		}
		addEvent(eventlog.Entry{
			Level:     eventlog.LevelError,
			Category:  eventlog.CategoryTelegram,
			Action:    "telegram." + rec.EventType,
			Title:     "Telegram 推送失败: " + rec.Title,
			Detail:    rec.Error,
			TargetTab: "settings",
		})
	})
	notifier.SetLowBalanceHook(func(accountID string, usage colab.UsageInfo, threshold float64) {
		detail := fmt.Sprintf("当前余额 %.2f 单元（预警阈值 %.2f），消耗速率 %.2f/hr，活跃分配 %d 个", usage.Balance, threshold, usage.UsageRateHourly, usage.ActiveAssignments)
		addEvent(eventlog.Entry{
			Level:     eventlog.LevelWarning,
			Category:  eventlog.CategoryAlert,
			Action:    "alert.low_balance",
			Title:     fmt.Sprintf("计算单元余额低于阈值 (%.2f)", usage.Balance),
			Detail:    detail,
			AccountID: accountID,
			TargetTab: "dashboard",
		})
	})

	jobMgr.SetHooks(func(job jobs.Job) {
		if (job.Type == jobs.JobNew && job.Status == jobs.StatusSucceeded) ||
			job.Type == jobs.JobExec ||
			job.Type == jobs.JobInstall {
			if job.AccountID != "" {
				svc.InvalidateSessionsForAccount(job.AccountID)
			} else {
				svc.InvalidateSessions()
			}
			go func(j jobs.Job) {
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				list, err := svc.ListSessionsWithOptions(ctx, true)
				cancel()
				if j.Type == jobs.JobNew && j.Status == jobs.StatusSucceeded && err == nil {
					hasOrphanForAccount := false
					for _, sess := range list {
						if sess.IsOrphan && (j.AccountID == "" || sess.AccountID == j.AccountID) {
							hasOrphanForAccount = true
							break
						}
					}
					if hasOrphanForAccount {
						time.Sleep(1500 * time.Millisecond)
						ctx2, cancel2 := context.WithTimeout(context.Background(), 25*time.Second)
						_, _ = svc.ListSessionsWithOptions(ctx2, true)
						cancel2()
					}
				}
			}(job)
		}
		notifier.NotifyJobFinished(job)
		recordJobFinishedEvent(addEvent, job)
	}, func(job jobs.Job) {
		notifier.NotifyRetryProgress(job)
	})
	jobMgr.SetSessionExistsChecker(func(accountID, name string) bool {
		return colab.HasLocalSession(store.ResolveAccountSessionFilePath(accountID), name)
	})
	jobMgr.SetProvisionReconciler(svc)

	telCollector := telemetry.NewCollector(runner, store)
	telCollector.SetSSHExecutor(sshPool)
	telCollector.SetTransport(execTransport)
	telCollector.SetRegistry(nodeReg)

	termBridge := terminal.NewBridge(runner, store, sshPool)
	jasnaMgr := jasna.NewManager(runner, store, notifier, logger)
	jasnaMgr.SetEventHook(addEvent)
	jasnaMgr.SetSSHPool(sshPool)
	jasnaMgr.SetTransport(execTransport)
	jasnaMgr.SetRegistry(nodeReg)

	telCollector.SetLiveSnapshotProvider(func(session string, maxAge time.Duration) (*telemetry.LiveNodeSnapshot, bool) {
		ov, ok := jasnaMgr.FreshOverviewSnapshot(session, maxAge)
		if !ok || ov == nil {
			return nil, false
		}
		gpus := make([]telemetry.GPUInfo, 0, len(ov.GPUs))
		for _, g := range ov.GPUs {
			gpus = append(gpus, telemetry.GPUInfo{
				Name:        g.Name,
				UtilPercent: g.UtilPercent,
				MemUsedMB:   g.MemUsedMB,
				MemTotalMB:  g.MemTotalMB,
				TempC:       g.TempC,
				PowerW:      g.PowerW,
			})
		}
		if len(gpus) == 0 && ov.GPU != nil {
			gpus = append(gpus, telemetry.GPUInfo{
				Name:        ov.GPU.Name,
				UtilPercent: ov.GPU.UtilPercent,
				MemUsedMB:   ov.GPU.MemUsedMB,
				MemTotalMB:  ov.GPU.MemTotalMB,
				TempC:       ov.GPU.TempC,
				PowerW:      ov.GPU.PowerW,
			})
		}
		osInfo := strings.TrimSpace(ov.Env.OSPrettyName)
		if osInfo == "" {
			osInfo = strings.TrimSpace(ov.Env.OSID)
		}
		disks := make([]telemetry.DiskMountInfo, 0, len(ov.Env.Disks))
		for _, d := range ov.Env.Disks {
			disks = append(disks, telemetry.DiskMountInfo{
				MountPoint: d.MountPoint,
				Device:     d.Device,
				FSType:     d.FSType,
				UsedGB:     d.UsedGB,
				TotalGB:    d.TotalGB,
				FreeGB:     d.FreeGB,
				IsPrimary:  d.IsPrimary,
			})
		}
		return &telemetry.LiveNodeSnapshot{
			Session:         ov.Session,
			Streaming:       jasnaMgr.IsStreamHealthy(session),
			CollectedAt:     ov.CollectedAt,
			OSInfo:          osInfo,
			CPUCores:        ov.Env.CPUCores,
			CPUUsagePercent: ov.Env.CPUUsagePercent,
			RAMUsedGB:       ov.Env.RAMUsedGB,
			RAMTotalGB:      ov.Env.RAMTotalGB,
			DiskUsedGB:      ov.Env.DiskUsedGB,
			DiskTotalGB:     ov.Env.DiskTotalGB,
			Disks:           disks,
			LibCUDAOK:        ov.Env.LibCUDAOK,
			DriveMounted:     ov.Env.DriveMounted,
			RcloneConfigured: jasnaMgr.IsRcloneConfiguredForSession(session),
			RcloneQuota:      jasnaMgr.CachedRcloneQuota(session),
			GPUs:             gpus,
		}, true
	})

	telCollector.StartBackground()
	defer telCollector.Shutdown()
	jasnaMgr.StartWatcher()
	defer jasnaMgr.Shutdown()

	oauthMgr := colab.NewOAuthFlowManager(store)

	srv := server.New(server.Options{
		Logger:    logger,
		Store:     store,
		ColabSvc:  svc,
		NodeReg:   nodeReg,
		Transport: execTransport,
		FileSvc:   fileSvc,
		Jobs:      jobMgr,
		Telemetry: telCollector,
		Terminal:  termBridge,
		Notifier:  notifier,
		Jasna:     jasnaMgr,
		SSHPool:   sshPool,
		OAuth:     oauthMgr,
		EventLog:  eventLog,
		AuthToken: *token,
		UIHandler: webui.Handler(),
	})

	bin, binErr := store.ResolveColabBin()
	if store.IsColabEnabled() {
		if binErr == nil {
			logger.Info("detected colab cli", "path", bin)
			svc.StartBackground()
		} else {
			logger.Info("colab extension enabled but colab cli not found in PATH; running in local/SSH node mode", "err", binErr)
		}
	} else {
		logger.Info("colab extension disabled; running Jasna Studio in local/SSH node mode")
	}
	nodeReg.StartBackground()

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	displayURL := fmt.Sprintf("http://%s", *addr)
	logger.Info("Jasna Studio starting", "version", version.Version, "url", displayURL, "auth_protected", *token != "")

	if *openUI {
		go func() {
			time.Sleep(400 * time.Millisecond)
			openBrowser(displayURL)
		}()
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		if err != nil {
			logger.Error("http server stopped unexpectedly", "err", err)
			os.Exit(1)
		}
	case <-sigCtx.Done():
		logger.Info("shutting down Jasna Studio...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
		jobMgr.Shutdown()
	}
}

func openBrowser(targetURL string) {
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL).Start()
	case "darwin":
		_ = exec.Command("open", targetURL).Start()
	default:
		_ = exec.Command("xdg-open", targetURL).Start()
	}
}

func enrichLogEntry(store *config.Store, entry eventlog.Entry) eventlog.Entry {
	if store == nil {
		return entry
	}
	if entry.Session != "" {
		if nk, err := nodes.ParseNodeKey(entry.Session); err == nil {
			switch nk.Provider {
			case nodes.ProviderLocal:
				if entry.SessionName == "" {
					name := strings.TrimSpace(store.GetLocalNode().Name)
					if name == "" {
						name = "本机节点"
					}
					entry.SessionName = name
				}
				return entry
			case nodes.ProviderSSH:
				if entry.SessionName == "" {
					name := nk.ID
					if cfg, ok := store.GetSSHNode(nk.ID); ok {
						if custom := strings.TrimSpace(cfg.Name); custom != "" {
							name = custom
						}
					}
					entry.SessionName = name
				}
				return entry
			}
		}
		if ref, err := colab.ParseSessionRef(entry.Session, config.DefaultSystemAccountID); err == nil {
			if entry.SessionName == "" {
				entry.SessionName = ref.SessionName
			}
			if entry.AccountID == "" {
				entry.AccountID = ref.AccountID
			}
		}
	}
	if entry.AccountID != "" && (entry.AccountName == "" || entry.AccountColor == "") {
		acc := store.ResolveAccount(entry.AccountID)
		if entry.AccountName == "" {
			entry.AccountName = acc.Name
		}
		if entry.AccountColor == "" {
			entry.AccountColor = acc.Color
		}
	}
	return entry
}

func recordJobFinishedEvent(addEvent func(eventlog.Entry), job jobs.Job) {
	durStr := formatJobDur(job)
	reason := strings.TrimSpace(job.Hint)
	if reason == "" {
		reason = strings.TrimSpace(job.Error)
	}
	if reason == "" {
		reason = fmt.Sprintf("退出码 %d", job.ExitCode)
	}

	var (
		lvl       eventlog.Level
		cat       eventlog.Category
		action    string
		title     string
		detail    string
		targetTab string
	)

	switch job.Type {
	case jobs.JobNew:
		cat = eventlog.CategoryDevice
		targetTab = "devices"
		switch job.Status {
		case jobs.StatusSucceeded:
			lvl = eventlog.LevelSuccess
			action = "device.created"
			title = "设备创建成功 · " + job.Title
			detail = fmt.Sprintf("尝试 %d 次，耗时 %s", max(1, job.Attempt), durStr)
		case jobs.StatusCancelled:
			lvl = eventlog.LevelWarning
			action = "device.create_cancelled"
			title = "设备创建已取消 · " + job.Title
			detail = fmt.Sprintf("已尝试 %d 次后手动取消", max(1, job.Attempt))
		default:
			lvl = eventlog.LevelError
			action = "device.create_failed"
			title = "设备创建失败 · " + job.Title
			detail = fmt.Sprintf("已尝试 %d 次: %s", max(1, job.Attempt), reason)
		}
	case jobs.JobExec:
		cat = eventlog.CategoryJob
		targetTab = "workbench"
		switch job.Status {
		case jobs.StatusSucceeded:
			lvl = eventlog.LevelSuccess
			action = "job.exec_done"
			title = "代码执行完成 · " + job.Title
			detail = fmt.Sprintf("退出码 %d，产物 %d 个，耗时 %s", job.ExitCode, len(job.Artifacts), durStr)
		case jobs.StatusCancelled:
			lvl = eventlog.LevelWarning
			action = "job.exec_cancelled"
			title = "代码执行已取消 · " + job.Title
			detail = "任务已手动取消"
		default:
			lvl = eventlog.LevelError
			action = "job.exec_failed"
			title = "代码执行失败 · " + job.Title
			detail = fmt.Sprintf("退出码 %d: %s", job.ExitCode, reason)
		}
	case jobs.JobInstall:
		cat = eventlog.CategoryJob
		targetTab = "packages"
		switch job.Status {
		case jobs.StatusSucceeded:
			lvl = eventlog.LevelSuccess
			action = "job.install_done"
			title = "Python 包安装完成 · " + job.Title
			detail = fmt.Sprintf("退出码 %d，耗时 %s", job.ExitCode, durStr)
		case jobs.StatusCancelled:
			lvl = eventlog.LevelWarning
			action = "job.install_cancelled"
			title = "Python 包安装已取消 · " + job.Title
			detail = "任务已手动取消"
		default:
			lvl = eventlog.LevelError
			action = "job.install_failed"
			title = "Python 包安装失败 · " + job.Title
			detail = fmt.Sprintf("退出码 %d: %s", job.ExitCode, reason)
		}
	default:
		return
	}

	addEvent(eventlog.Entry{
		Level:     lvl,
		Category:  cat,
		Action:    action,
		Title:     title,
		Detail:    detail,
		AccountID: job.AccountID,
		Session:   job.Session,
		TargetID:  job.ID,
		TargetTab: targetTab,
	})
}

func formatJobDur(job jobs.Job) string {
	start := job.CreatedAt
	if job.StartedAt != nil {
		start = *job.StartedAt
	}
	end := time.Now()
	if job.FinishedAt != nil {
		end = *job.FinishedAt
	}
	d := end.Sub(start).Round(time.Second)
	if d < time.Second {
		return "< 1s"
	}
	return d.String()
}
