package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
)

type WorkerUpgradeResult struct {
	Upgraded      bool   `json:"upgraded"`
	WorkerVersion string `json:"worker_version"`
	Message       string `json:"message"`
}

func cmdUpgradeWorker(args []string) error {
	var jasnaRoot, workerSHA string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--jasna-root":
			if i+1 < len(args) {
				jasnaRoot = args[i+1]
				i++
			}
		case "--worker-sha":
			if i+1 < len(args) {
				workerSHA = args[i+1]
				i++
			}
		}
	}
	_ = resolveJasnaRoot(jasnaRoot)

	return withQueueLock(func() error {
		meta := map[string]any{
			"worker_version": workerVersion,
			"worker_sha256":  workerSHA,
			"upgraded_at":    utcNow(),
		}
		if err := saveJSONAtomic(filepath.Join(stateBase, "worker_meta.json"), meta); err != nil {
			return err
		}

		res := WorkerUpgradeResult{
			Upgraded:      true,
			WorkerVersion: workerVersion,
			Message:       fmt.Sprintf("Worker 已更新至 v%s", workerVersion),
		}
		b, _ := json.Marshal(res)
		fmt.Println(upgradeSentinel + string(b))
		return nil
	})
}
