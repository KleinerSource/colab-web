package server

import (
	"fmt"
	"net/http"
	"strings"

	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/jasna"
)

func findJasnaKeyStatus(snap jasna.JasnaKeysSnapshot, id string) *jasna.JasnaKeyStatus {
	for i := range snap.Keys {
		if snap.Keys[i].ID == id {
			cp := snap.Keys[i]
			return &cp
		}
	}
	return nil
}

func (s *Server) handleListJasnaKeys(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	writeJSON(w, http.StatusOK, s.jasna.GetKeyPoolSnapshot())
}

func (s *Server) handleCreateJasnaKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	ks := s.jasna.GetKeyStore()
	if ks == nil {
		writeError(w, http.StatusServiceUnavailable, "Jasna Key 管理器未初始化", "")
		return
	}
	var body struct {
		Name        string                      `json:"name"`
		LicenseCode string                      `json:"license_code"`
		Enabled     *bool                       `json:"enabled"`
		MaxSlots    *int                        `json:"max_slots"`
		Notes       string                      `json:"notes"`
		Items       []jasna.CreateJasnaKeyInput `json:"items"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的 Key 请求 JSON", "")
		return
	}

	if len(body.Items) > 0 {
		results, err := ks.AddBatch(body.Items)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error(), "")
			return
		}
		var created, duplicates, invalid int
		for _, item := range results {
			switch item.Status {
			case "created":
				created++
			case "duplicate":
				duplicates++
			default:
				invalid++
			}
		}
		if created > 0 {
			s.jasna.EmitKeysSnapshot()
			s.jasna.EmitTaskPoolSnapshot()
			s.recordAccountEvent(
				eventlog.LevelSuccess,
				eventlog.CategoryJasna,
				"jasna.key_batch_imported",
				fmt.Sprintf("批量导入 %d 个 Jasna Key", created),
				fmt.Sprintf("成功 %d，重复跳过 %d，无效 %d", created, duplicates, invalid),
				"",
				"",
				"jasna",
			)
		}
		snap := s.jasna.GetKeyPoolSnapshot()
		status := http.StatusOK
		if created > 0 {
			status = http.StatusCreated
		}
		writeJSON(w, status, map[string]any{
			"created":    created,
			"duplicates": duplicates,
			"invalid":    invalid,
			"results":    results,
			"snapshot":   snap,
		})
		return
	}

	rec, err := ks.Add(jasna.CreateJasnaKeyInput{
		Name:        body.Name,
		LicenseCode: body.LicenseCode,
		Enabled:     body.Enabled,
		MaxSlots:    body.MaxSlots,
		Notes:       body.Notes,
	})
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "已存在") {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error(), "")
		return
	}

	s.jasna.EmitKeysSnapshot()
	s.jasna.EmitTaskPoolSnapshot()
	masked := jasna.MaskLicenseCode(rec.LicenseCode)
	s.recordAccountEvent(
		eventlog.LevelSuccess,
		eventlog.CategoryJasna,
		"jasna.key_created",
		fmt.Sprintf("新增 Jasna Key: %s", rec.Name),
		fmt.Sprintf("Key %s (%s)", rec.Name, masked),
		"",
		"",
		"jasna",
	)
	snap := s.jasna.GetKeyPoolSnapshot()
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":      findJasnaKeyStatus(snap, rec.ID),
		"snapshot": snap,
	})
}

func (s *Server) handleUpdateJasnaKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	ks := s.jasna.GetKeyStore()
	if ks == nil {
		writeError(w, http.StatusServiceUnavailable, "Jasna Key 管理器未初始化", "")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if !jasna.IsValidJasnaKeyID(id) {
		writeError(w, http.StatusBadRequest, "无效的 Jasna Key ID", "")
		return
	}
	var body jasna.UpdateJasnaKeyInput
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的 Key 更新 JSON", "")
		return
	}
	rec, err := ks.Update(id, body)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "不存在") {
			status = http.StatusNotFound
		} else if strings.Contains(err.Error(), "已存在") {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error(), "")
		return
	}

	s.jasna.EmitKeysSnapshot()
	s.jasna.EmitTaskPoolSnapshot()
	s.recordAccountEvent(
		eventlog.LevelInfo,
		eventlog.CategoryJasna,
		"jasna.key_updated",
		fmt.Sprintf("更新 Jasna Key: %s", rec.Name),
		fmt.Sprintf("启用状态: %v，可用配额: %d/3 (%s)", rec.Enabled, rec.EffectiveMaxSlots(), jasna.MaskLicenseCode(rec.LicenseCode)),
		"",
		"",
		"jasna",
	)
	snap := s.jasna.GetKeyPoolSnapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"key":      findJasnaKeyStatus(snap, rec.ID),
		"snapshot": snap,
	})
}

func (s *Server) handleDeleteJasnaKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	ks := s.jasna.GetKeyStore()
	if ks == nil {
		writeError(w, http.StatusServiceUnavailable, "Jasna Key 管理器未初始化", "")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if !jasna.IsValidJasnaKeyID(id) {
		writeError(w, http.StatusBadRequest, "无效的 Jasna Key ID", "")
		return
	}

	snapBefore := s.jasna.GetKeyPoolSnapshot()
	existing := findJasnaKeyStatus(snapBefore, id)
	if existing == nil {
		writeError(w, http.StatusNotFound, "Jasna Key 不存在", "")
		return
	}
	if existing.ActiveProcesses > 0 || existing.InFlightSlots > 0 {
		writeError(w, http.StatusConflict, "该 Key 当前仍有运行中进程或调度中任务，请等待任务结束或停止后再删除", "")
		return
	}

	if err := ks.Delete(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	s.jasna.EmitKeysSnapshot()
	s.jasna.EmitTaskPoolSnapshot()
	s.recordAccountEvent(
		eventlog.LevelWarning,
		eventlog.CategoryJasna,
		"jasna.key_deleted",
		fmt.Sprintf("删除 Jasna Key: %s", existing.Name),
		existing.MaskedCode,
		"",
		"",
		"jasna",
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"snapshot": s.jasna.GetKeyPoolSnapshot(),
	})
}

func (s *Server) handleBatchActivateJasnaKeys(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	var req jasna.BatchActivateKeysRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的批量激活请求 JSON", "")
		return
	}
	resp, err := s.jasna.BatchActivateNodes(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	if !req.DryRun {
		s.jasna.EmitKeysSnapshot()
		lvl := eventlog.LevelSuccess
		if resp.Failed > 0 && resp.Activated == 0 {
			lvl = eventlog.LevelError
		} else if resp.Failed > 0 {
			lvl = eventlog.LevelWarning
		} else if resp.Activated == 0 {
			lvl = eventlog.LevelInfo
		}
		s.recordAccountEvent(
			lvl,
			eventlog.CategoryJasna,
			"jasna.key_batch_activate",
			fmt.Sprintf("批量 Key 激活完成（激活 %d，跳过 %d，失败 %d）", resp.Activated, resp.Skipped, resp.Failed),
			"",
			"",
			"",
			"jasna",
		)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDeactivateNodeJasnaKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	keyID := strings.TrimSpace(r.PathValue("keyId"))
	if err := s.jasna.DeactivateNodeKey(r.Context(), session, keyID); err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.key_deactivate_failed", "解绑节点 Jasna Key 失败", err.Error(), session, "", "jasna")
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	s.jasna.EmitKeysSnapshot()
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "jasna.key_deactivated", "已解绑节点 Jasna Key", fmt.Sprintf("key_id=%s", keyID), session, "", "jasna")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"snapshot": s.jasna.GetKeyPoolSnapshot(),
	})
}
