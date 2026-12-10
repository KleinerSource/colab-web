package jasna

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	MaxSlotsPerJasnaKey         = 3
	MinWorkerVersionForMultiKey = "2.7.0"
)

var reJasnaKeyID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// JasnaKeyRecord represents a persisted Jasna license key in jasna_keys.json (mode 0600).
type JasnaKeyRecord struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	LicenseCode        string `json:"license_code"`
	CodeFingerprint    string `json:"code_fingerprint"`
	Enabled            bool   `json:"enabled"`
	ExternalUsedSlots  int    `json:"external_used_slots,omitempty"` // 0..3 slots already consumed outside Jasna Studio
	Notes              string `json:"notes,omitempty"`
	LimitBlockedUntil  string `json:"limit_blocked_until,omitempty"`
	LimitBlockedReason string `json:"limit_blocked_reason,omitempty"`
	LimitBlockedNode   string `json:"limit_blocked_node,omitempty"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
	LastUsedAt         string `json:"last_used_at,omitempty"`
}

// EffectiveMaxSlots returns the remaining slots (0..MaxSlotsPerJasnaKey) allocated to Jasna Studio.
func (r JasnaKeyRecord) EffectiveMaxSlots() int {
	ext := r.ExternalUsedSlots
	if ext < 0 {
		ext = 0
	} else if ext > MaxSlotsPerJasnaKey {
		ext = MaxSlotsPerJasnaKey
	}
	return MaxSlotsPerJasnaKey - ext
}

func resolveExternalUsedFromMaxSlots(maxSlots *int) (int, error) {
	if maxSlots == nil {
		return 0, nil
	}
	v := *maxSlots
	if v < 0 || v > MaxSlotsPerJasnaKey {
		return 0, fmt.Errorf("每个 Key 的剩余可用次数必须在 0 到 %d 之间", MaxSlotsPerJasnaKey)
	}
	return MaxSlotsPerJasnaKey - v, nil
}

// KeyCooldownLease represents one lingering 15-minute online license slot
// after a non-trial Jasna process exits abnormally (crash, cancel, remote lost, VM reclaim).
type KeyCooldownLease struct {
	TaskID    string `json:"task_id,omitempty"`
	StoppedAt string `json:"stopped_at,omitempty"`
	Until     string `json:"until"`
	Reason    string `json:"reason,omitempty"`
}

// KeyNodeBinding persists active node bindings and 15-minute cooldown leases for a key.
type KeyNodeBinding struct {
	KeyID              string             `json:"key_id"`
	NodeKey            string             `json:"node_key"`
	NodeName           string             `json:"node_name,omitempty"`
	ActivatedAt        string             `json:"activated_at,omitempty"`
	LastJasnaStartedAt string             `json:"last_jasna_started_at,omitempty"`
	CooldownUntil      string             `json:"cooldown_until,omitempty"`
	CooldownLeases     []KeyCooldownLease `json:"cooldown_leases,omitempty"`
}

type persistedJasnaKeysFile struct {
	Version  int              `json:"version"`
	Keys     []JasnaKeyRecord `json:"keys"`
	Bindings []KeyNodeBinding `json:"bindings,omitempty"`
}

// JasnaKeyNodeUsage describes one node's live binding, process count, or cooldown lease on a key.
type JasnaKeyNodeUsage struct {
	NodeKey         string `json:"node_key"`
	NodeName        string `json:"node_name"`
	Online          bool   `json:"online"`
	ActiveProcesses int    `json:"active_processes"`
	InFlightSlots   int    `json:"in_flight_slots"`
	CooldownSlots   int    `json:"cooldown_slots,omitempty"`
	CooldownUntil   string `json:"cooldown_until,omitempty"`
	ActivatedAt     string `json:"activated_at,omitempty"`
}

// JasnaKeyStatus is the API-safe view of a managed Jasna key (never contains plaintext license_code).
type JasnaKeyStatus struct {
	ID                 string              `json:"id"`
	Name               string              `json:"name"`
	MaskedCode         string              `json:"masked_code"`
	CodeFingerprint    string              `json:"code_fingerprint"`
	Enabled            bool                `json:"enabled"`
	Notes              string              `json:"notes,omitempty"`
	MaxSlots           int                 `json:"max_slots"`
	ExternalUsedSlots  int                 `json:"external_used_slots"`
	ActiveProcesses    int                 `json:"active_processes"`
	InFlightSlots      int                 `json:"in_flight_slots"`
	CooldownSlots      int                 `json:"cooldown_slots,omitempty"`
	CooldownUntil      string              `json:"cooldown_until,omitempty"`
	LimitBlockedUntil  string              `json:"limit_blocked_until,omitempty"`
	LimitBlockedReason string              `json:"limit_blocked_reason,omitempty"`
	ActiveDevices      int                 `json:"active_devices"`
	FreeProcessSlots   int                 `json:"free_process_slots"`
	FreeDeviceSlots    int                 `json:"free_device_slots"`
	Status             string              `json:"status"` // available | busy | full | cooldown | disabled
	Nodes              []JasnaKeyNodeUsage `json:"nodes"`
	CreatedAt          string              `json:"created_at"`
	UpdatedAt          string              `json:"updated_at"`
	LastUsedAt         string              `json:"last_used_at,omitempty"`
}

// JasnaKeyPoolSummary aggregates capacity and occupancy across all enabled keys.
type JasnaKeyPoolSummary struct {
	TotalKeys             int `json:"total_keys"`
	EnabledKeys           int `json:"enabled_keys"`
	TotalProcessCapacity  int `json:"total_process_capacity"`
	ActiveProcesses       int `json:"active_processes"`
	FreeProcessSlots      int `json:"free_process_slots"`
	TotalDeviceCapacity   int `json:"total_device_capacity"`
	ActiveDevices         int `json:"active_devices"`
	FreeDeviceSlots       int `json:"free_device_slots"`
	UnactivatedOnlineNode int `json:"unactivated_online_nodes"`
}

// JasnaKeysSnapshot is returned by GET /api/jasna/keys and pushed via SSE `jasna_keys`.
type JasnaKeysSnapshot struct {
	Keys      []JasnaKeyStatus    `json:"keys"`
	Summary   JasnaKeyPoolSummary `json:"summary"`
	UpdatedAt string              `json:"updated_at"`
}

// CreateJasnaKeyInput defines parameters for adding a single managed key.
type CreateJasnaKeyInput struct {
	Name        string `json:"name"`
	LicenseCode string `json:"license_code"`
	Enabled     *bool  `json:"enabled,omitempty"`
	MaxSlots    *int   `json:"max_slots,omitempty"`
	Notes       string `json:"notes,omitempty"`
}

// UpdateJasnaKeyInput defines mutable fields when updating a managed key.
type UpdateJasnaKeyInput struct {
	Name        *string `json:"name,omitempty"`
	LicenseCode *string `json:"license_code,omitempty"`
	Enabled     *bool   `json:"enabled,omitempty"`
	MaxSlots    *int    `json:"max_slots,omitempty"`
	Notes       *string `json:"notes,omitempty"`
}

// BatchCreateJasnaKeysItemResult reports the outcome of one row in a batch import request.
type BatchCreateJasnaKeysItemResult struct {
	Index   int             `json:"index"`
	Name    string          `json:"name"`
	Status  string          `json:"status"` // created | duplicate | invalid
	Message string          `json:"message,omitempty"`
	Key     *JasnaKeyStatus `json:"key,omitempty"`
}

// IsValidJasnaKeyID validates a managed Jasna key identifier.
func IsValidJasnaKeyID(id string) bool {
	return reJasnaKeyID.MatchString(strings.TrimSpace(id))
}

// GenerateJasnaKeyID returns a unique safe key ID like "jkey_1a2b3c4d".
func GenerateJasnaKeyID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("jkey_%08x", time.Now().UnixNano()&0xffffffff)
	}
	return "jkey_" + hex.EncodeToString(b[:])
}

// ComputeKeyFingerprint computes a stable 16-char SHA-256 prefix for duplicate detection.
func ComputeKeyFingerprint(code string) string {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:])[:16]
}

// MaskLicenseCode returns a display-safe masked representation of a Jasna license code.
func MaskLicenseCode(code string) string {
	s := strings.TrimSpace(code)
	if s == "" {
		return ""
	}
	r := []rune(s)
	n := len(r)
	if n <= 4 {
		return strings.Repeat("*", n)
	}
	if n <= 8 {
		return string(r[:2]) + "****" + string(r[n-2:])
	}
	return string(r[:4]) + "****" + string(r[n-4:])
}

// JasnaKeyStore provides thread-safe persistent storage of managed Jasna license keys and node bindings.
type JasnaKeyStore struct {
	mu       sync.RWMutex
	path     string
	keys     map[string]JasnaKeyRecord
	order    []string
	bindings map[string]KeyNodeBinding // key: keyID + "|" + canonicalNodeKey
}

// NewJasnaKeyStore initializes and loads a JasnaKeyStore from filePath (or runs in-memory when empty).
func NewJasnaKeyStore(filePath string) *JasnaKeyStore {
	s := &JasnaKeyStore{
		path:     strings.TrimSpace(filePath),
		keys:     make(map[string]JasnaKeyRecord),
		bindings: make(map[string]KeyNodeBinding),
	}
	s.load()
	return s
}

func keyBindingMapKey(keyID, nodeKey string) string {
	canon := canonicalSessionKey(nodeKey)
	if canon == "" {
		canon = strings.TrimSpace(nodeKey)
	}
	return strings.TrimSpace(keyID) + "|" + canon
}

func cloneKeyRecord(rec JasnaKeyRecord) JasnaKeyRecord {
	return rec
}

func (s *JasnaKeyStore) load() {
	if s.path == "" {
		return
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return
	}
	var persisted persistedJasnaKeysFile
	if err := json.Unmarshal(raw, &persisted); err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = make(map[string]JasnaKeyRecord, len(persisted.Keys))
	s.order = make([]string, 0, len(persisted.Keys))
	for _, k := range persisted.Keys {
		k.ID = strings.TrimSpace(k.ID)
		k.LicenseCode = strings.TrimSpace(k.LicenseCode)
		if !IsValidJasnaKeyID(k.ID) || k.LicenseCode == "" {
			continue
		}
		if k.CodeFingerprint == "" {
			k.CodeFingerprint = ComputeKeyFingerprint(k.LicenseCode)
		}
		if strings.TrimSpace(k.Name) == "" {
			k.Name = k.ID
		}
		if k.ExternalUsedSlots < 0 {
			k.ExternalUsedSlots = 0
		} else if k.ExternalUsedSlots > MaxSlotsPerJasnaKey {
			k.ExternalUsedSlots = MaxSlotsPerJasnaKey
		}
		if _, exists := s.keys[k.ID]; !exists {
			s.order = append(s.order, k.ID)
		}
		s.keys[k.ID] = k
	}
	s.bindings = make(map[string]KeyNodeBinding, len(persisted.Bindings))
	for _, b := range persisted.Bindings {
		b.KeyID = strings.TrimSpace(b.KeyID)
		b.NodeKey = canonicalSessionKey(b.NodeKey)
		if _, ok := s.keys[b.KeyID]; !ok || b.NodeKey == "" {
			continue
		}
		s.bindings[keyBindingMapKey(b.KeyID, b.NodeKey)] = b
	}
}

func (s *JasnaKeyStore) persistLocked() error {
	if s.path == "" {
		return nil
	}
	keysSlice := make([]JasnaKeyRecord, 0, len(s.order))
	for _, id := range s.order {
		if rec, ok := s.keys[id]; ok {
			keysSlice = append(keysSlice, rec)
		}
	}
	bindingsSlice := make([]KeyNodeBinding, 0, len(s.bindings))
	for _, b := range s.bindings {
		bindingsSlice = append(bindingsSlice, b)
	}
	sort.Slice(bindingsSlice, func(i, j int) bool {
		if bindingsSlice[i].KeyID != bindingsSlice[j].KeyID {
			return bindingsSlice[i].KeyID < bindingsSlice[j].KeyID
		}
		return bindingsSlice[i].NodeKey < bindingsSlice[j].NodeKey
	})
	payload := persistedJasnaKeysFile{
		Version:  1,
		Keys:     keysSlice,
		Bindings: bindingsSlice,
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp_jasna_keys_*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// List returns copies of all stored JasnaKeyRecord entries in insertion order.
func (s *JasnaKeyStore) List() []JasnaKeyRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]JasnaKeyRecord, 0, len(s.order))
	for _, id := range s.order {
		if rec, ok := s.keys[id]; ok {
			out = append(out, cloneKeyRecord(rec))
		}
	}
	return out
}

// Get returns a copy of a stored JasnaKeyRecord by ID.
func (s *JasnaKeyStore) Get(id string) (JasnaKeyRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.keys[strings.TrimSpace(id)]
	if !ok {
		return JasnaKeyRecord{}, false
	}
	return cloneKeyRecord(rec), true
}

// FindByFingerprint looks up an existing key record matching a license code fingerprint.
func (s *JasnaKeyStore) FindByFingerprint(fp string) (JasnaKeyRecord, bool) {
	target := strings.TrimSpace(fp)
	if target == "" {
		return JasnaKeyRecord{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, id := range s.order {
		if rec, ok := s.keys[id]; ok && rec.CodeFingerprint == target {
			return cloneKeyRecord(rec), true
		}
	}
	return JasnaKeyRecord{}, false
}

// Add inserts a new Jasna key record, rejecting empty or duplicate license codes.
func (s *JasnaKeyStore) Add(input CreateJasnaKeyInput) (JasnaKeyRecord, error) {
	code := strings.TrimSpace(input.LicenseCode)
	if code == "" {
		return JasnaKeyRecord{}, errors.New("Jasna 激活码不能为空")
	}
	fp := ComputeKeyFingerprint(code)
	name := strings.TrimSpace(input.Name)
	notes := strings.TrimSpace(input.Notes)
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	extUsed, err := resolveExternalUsedFromMaxSlots(input.MaxSlots)
	if err != nil {
		return JasnaKeyRecord{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.order {
		if rec, ok := s.keys[id]; ok && rec.CodeFingerprint == fp {
			return JasnaKeyRecord{}, fmt.Errorf("该激活码已存在（名称：%s）", rec.Name)
		}
	}
	if name == "" {
		name = fmt.Sprintf("Key #%d", len(s.order)+1)
	}
	id := GenerateJasnaKeyID()
	for _, exists := s.keys[id]; exists; _, exists = s.keys[id] {
		id = GenerateJasnaKeyID()
	}
	now := time.Now().UTC().Format(time.RFC3339)
	rec := JasnaKeyRecord{
		ID:                id,
		Name:              name,
		LicenseCode:       code,
		CodeFingerprint:   fp,
		Enabled:           enabled,
		ExternalUsedSlots: extUsed,
		Notes:             notes,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	s.keys[id] = rec
	s.order = append(s.order, id)
	if err := s.persistLocked(); err != nil {
		delete(s.keys, id)
		s.order = s.order[:len(s.order)-1]
		return JasnaKeyRecord{}, err
	}
	return cloneKeyRecord(rec), nil
}

// AddBatch imports multiple keys in a single atomic persistence operation, skipping duplicates or blanks.
func (s *JasnaKeyStore) AddBatch(items []CreateJasnaKeyInput) ([]BatchCreateJasnaKeysItemResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	existingFP := make(map[string]JasnaKeyRecord, len(s.keys))
	for _, id := range s.order {
		if rec, ok := s.keys[id]; ok {
			existingFP[rec.CodeFingerprint] = rec
		}
	}

	results := make([]BatchCreateJasnaKeysItemResult, 0, len(items))
	addedIDs := make([]string, 0, len(items))
	now := time.Now().UTC().Format(time.RFC3339)

	for idx, item := range items {
		code := strings.TrimSpace(item.LicenseCode)
		name := strings.TrimSpace(item.Name)
		if code == "" {
			results = append(results, BatchCreateJasnaKeysItemResult{
				Index:   idx,
				Name:    name,
				Status:  "invalid",
				Message: "激活码为空",
			})
			continue
		}
		fp := ComputeKeyFingerprint(code)
		if dup, ok := existingFP[fp]; ok {
			results = append(results, BatchCreateJasnaKeysItemResult{
				Index:   idx,
				Name:    dup.Name,
				Status:  "duplicate",
				Message: fmt.Sprintf("重复激活码，已存在 Key「%s」", dup.Name),
			})
			continue
		}
		if name == "" {
			name = fmt.Sprintf("Key #%d", len(s.order)+1)
		}
		enabled := true
		if item.Enabled != nil {
			enabled = *item.Enabled
		}
		extUsed, slotErr := resolveExternalUsedFromMaxSlots(item.MaxSlots)
		if slotErr != nil {
			results = append(results, BatchCreateJasnaKeysItemResult{
				Index:   idx,
				Name:    name,
				Status:  "invalid",
				Message: slotErr.Error(),
			})
			continue
		}
		id := GenerateJasnaKeyID()
		for _, exists := s.keys[id]; exists; _, exists = s.keys[id] {
			id = GenerateJasnaKeyID()
		}
		rec := JasnaKeyRecord{
			ID:                id,
			Name:              name,
			LicenseCode:       code,
			CodeFingerprint:   fp,
			Enabled:           enabled,
			ExternalUsedSlots: extUsed,
			Notes:             strings.TrimSpace(item.Notes),
			CreatedAt:         now,
			UpdatedAt:         now,
		}
		s.keys[id] = rec
		s.order = append(s.order, id)
		existingFP[fp] = rec
		addedIDs = append(addedIDs, id)
		effSlots := rec.EffectiveMaxSlots()
		statusView := JasnaKeyStatus{
			ID:                rec.ID,
			Name:              rec.Name,
			MaskedCode:        MaskLicenseCode(rec.LicenseCode),
			CodeFingerprint:   rec.CodeFingerprint,
			Enabled:           rec.Enabled,
			Notes:             rec.Notes,
			MaxSlots:          effSlots,
			ExternalUsedSlots: rec.ExternalUsedSlots,
			FreeProcessSlots:  effSlots,
			FreeDeviceSlots:   effSlots,
			Status:            "available",
			Nodes:             []JasnaKeyNodeUsage{},
			CreatedAt:         rec.CreatedAt,
			UpdatedAt:         rec.UpdatedAt,
		}
		if !rec.Enabled {
			statusView.Status = "disabled"
			statusView.FreeProcessSlots = 0
			statusView.FreeDeviceSlots = 0
		} else if effSlots == 0 {
			statusView.Status = "full"
		}
		results = append(results, BatchCreateJasnaKeysItemResult{
			Index:  idx,
			Name:   rec.Name,
			Status: "created",
			Key:    &statusView,
		})
	}

	if len(addedIDs) > 0 {
		if err := s.persistLocked(); err != nil {
			for _, id := range addedIDs {
				delete(s.keys, id)
			}
			s.order = s.order[:len(s.order)-len(addedIDs)]
			return nil, err
		}
	}
	return results, nil
}

// Update modifies mutable fields on an existing key record.
func (s *JasnaKeyStore) Update(id string, input UpdateJasnaKeyInput) (JasnaKeyRecord, error) {
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.keys[id]
	if !ok {
		return JasnaKeyRecord{}, fmt.Errorf("Jasna Key %q 不存在", id)
	}
	orig := rec
	if input.Name != nil {
		trimmed := strings.TrimSpace(*input.Name)
		if trimmed == "" {
			return JasnaKeyRecord{}, errors.New("Key 名称不能为空")
		}
		rec.Name = trimmed
	}
	if input.Notes != nil {
		rec.Notes = strings.TrimSpace(*input.Notes)
	}
	if input.Enabled != nil {
		rec.Enabled = *input.Enabled
	}
	if input.MaxSlots != nil {
		extUsed, err := resolveExternalUsedFromMaxSlots(input.MaxSlots)
		if err != nil {
			return JasnaKeyRecord{}, err
		}
		rec.ExternalUsedSlots = extUsed
	}
	if input.LicenseCode != nil {
		newCode := strings.TrimSpace(*input.LicenseCode)
		if newCode == "" {
			return JasnaKeyRecord{}, errors.New("激活码不能为空")
		}
		newFP := ComputeKeyFingerprint(newCode)
		for _, otherID := range s.order {
			if otherID == id {
				continue
			}
			if other, exists := s.keys[otherID]; exists && other.CodeFingerprint == newFP {
				return JasnaKeyRecord{}, fmt.Errorf("该激活码已被 Key「%s」使用", other.Name)
			}
		}
		rec.LicenseCode = newCode
		rec.CodeFingerprint = newFP
	}
	rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.keys[id] = rec
	if err := s.persistLocked(); err != nil {
		s.keys[id] = orig
		return JasnaKeyRecord{}, err
	}
	return cloneKeyRecord(rec), nil
}

// Delete removes a key record and its persisted node bindings.
func (s *JasnaKeyStore) Delete(id string) error {
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	orig, ok := s.keys[id]
	if !ok {
		return fmt.Errorf("Jasna Key %q 不存在", id)
	}
	delete(s.keys, id)
	nextOrder := make([]string, 0, len(s.order))
	for _, existingID := range s.order {
		if existingID != id {
			nextOrder = append(nextOrder, existingID)
		}
	}
	origOrder := s.order
	s.order = nextOrder
	removedBindings := make(map[string]KeyNodeBinding)
	for bk, b := range s.bindings {
		if b.KeyID == id {
			removedBindings[bk] = b
			delete(s.bindings, bk)
		}
	}
	if err := s.persistLocked(); err != nil {
		s.keys[id] = orig
		s.order = origOrder
		for bk, b := range removedBindings {
			s.bindings[bk] = b
		}
		return err
	}
	return nil
}

// ListBindings returns a snapshot of all persisted KeyNodeBinding entries.
func (s *JasnaKeyStore) ListBindings() []KeyNodeBinding {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]KeyNodeBinding, 0, len(s.bindings))
	for _, b := range s.bindings {
		out = append(out, b)
	}
	return out
}

// RecordActivation records that keyID has been activated on nodeKey (and updates LastUsedAt).
func (s *JasnaKeyStore) RecordActivation(keyID, nodeKey, nodeName string, now time.Time) {
	keyID = strings.TrimSpace(keyID)
	canonNode := canonicalSessionKey(nodeKey)
	if canonNode == "" {
		canonNode = strings.TrimSpace(nodeKey)
	}
	if keyID == "" || canonNode == "" {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowISO := now.UTC().Format(time.RFC3339)
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.keys[keyID]
	if !ok {
		return
	}
	rec.LastUsedAt = nowISO
	s.keys[keyID] = rec
	bk := keyBindingMapKey(keyID, canonNode)
	b := s.bindings[bk]
	b.KeyID = keyID
	b.NodeKey = canonNode
	if strings.TrimSpace(nodeName) != "" {
		b.NodeName = strings.TrimSpace(nodeName)
	}
	b.ActivatedAt = nowISO
	s.bindings[bk] = b
	_ = s.persistLocked()
}

// SetNodeBinding records exclusive activation of keyID on nodeKey (clearing any prior different key binding on that node).
func (s *JasnaKeyStore) SetNodeBinding(keyID, nodeKey, nodeName string, now time.Time) {
	keyID = strings.TrimSpace(keyID)
	canonNode := canonicalSessionKey(nodeKey)
	if canonNode == "" {
		canonNode = strings.TrimSpace(nodeKey)
	}
	if keyID == "" || canonNode == "" {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowISO := now.UTC().Format(time.RFC3339)
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.keys[keyID]
	if !ok {
		return
	}
	for bk, b := range s.bindings {
		if b.KeyID == keyID {
			continue
		}
		if b.NodeKey == canonNode || canonicalSessionKey(b.NodeKey) == canonNode {
			activeLeases := activeBindingCooldownLeases(b, now)
			if len(activeLeases) == 0 {
				delete(s.bindings, bk)
			} else {
				b.ActivatedAt = ""
				b.CooldownLeases = activeLeases
				b.CooldownUntil = activeLeases[len(activeLeases)-1].Until
				s.bindings[bk] = b
			}
		}
	}
	rec.LastUsedAt = nowISO
	s.keys[keyID] = rec
	bk := keyBindingMapKey(keyID, canonNode)
	b := s.bindings[bk]
	b.KeyID = keyID
	b.NodeKey = canonNode
	if strings.TrimSpace(nodeName) != "" {
		b.NodeName = strings.TrimSpace(nodeName)
	}
	b.ActivatedAt = nowISO
	s.bindings[bk] = b
	_ = s.persistLocked()
}

// RemoveBindingsForNode clears active key bindings for nodeKey while preserving unexpired
// 15-minute online license cooldown leases until they naturally expire.
func (s *JasnaKeyStore) RemoveBindingsForNode(nodeKey string) int {
	canonNode := canonicalSessionKey(nodeKey)
	if canonNode == "" {
		canonNode = strings.TrimSpace(nodeKey)
	}
	if canonNode == "" {
		return 0
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	changed := false
	for bk, b := range s.bindings {
		if b.NodeKey == canonNode || canonicalSessionKey(b.NodeKey) == canonNode || strings.TrimSpace(b.NodeKey) == strings.TrimSpace(nodeKey) {
			activeLeases := activeBindingCooldownLeases(b, now)
			if len(activeLeases) == 0 {
				delete(s.bindings, bk)
				removed++
				changed = true
				continue
			}
			hadActiveBinding := b.ActivatedAt != ""
			leasesTrimmed := len(activeLeases) != len(b.CooldownLeases)
			if hadActiveBinding || leasesTrimmed {
				b.ActivatedAt = ""
				b.CooldownLeases = activeLeases
				b.CooldownUntil = activeLeases[len(activeLeases)-1].Until
				s.bindings[bk] = b
				changed = true
				if hadActiveBinding {
					removed++
				}
			}
		}
	}
	if changed {
		_ = s.persistLocked()
	}
	return removed
}

// KeyIDsForNode returns sorted active key IDs bound to nodeKey in server-side storage.
func (s *JasnaKeyStore) KeyIDsForNode(nodeKey string) []string {
	canonNode := canonicalSessionKey(nodeKey)
	if canonNode == "" {
		canonNode = strings.TrimSpace(nodeKey)
	}
	if canonNode == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := make(map[string]struct{})
	var ids []string
	for _, b := range s.bindings {
		if b.ActivatedAt == "" {
			continue
		}
		if b.NodeKey != canonNode && canonicalSessionKey(b.NodeKey) != canonNode {
			continue
		}
		if _, exists := s.keys[b.KeyID]; !exists {
			continue
		}
		if _, dup := seen[b.KeyID]; dup {
			continue
		}
		seen[b.KeyID] = struct{}{}
		ids = append(ids, b.KeyID)
	}
	sort.Strings(ids)
	return ids
}

// activeBindingCooldownLeases returns deduplicated, unexpired cooldown leases for a binding sorted ascending by Until.
func activeBindingCooldownLeases(b KeyNodeBinding, now time.Time) []KeyCooldownLease {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var candidates []KeyCooldownLease
	for _, l := range b.CooldownLeases {
		candidates = append(candidates, l)
	}
	if len(candidates) == 0 && strings.TrimSpace(b.CooldownUntil) != "" {
		if until, okTS := parseTaskTimestamp(b.CooldownUntil); okTS && until.After(now) {
			candidates = append(candidates, KeyCooldownLease{
				TaskID:    "legacy_cooldown",
				StoppedAt: b.LastJasnaStartedAt,
				Until:     until.UTC().Format(time.RFC3339),
			})
		}
	}
	return mergeKeyCooldownLeases(candidates, now)
}

func mergeKeyCooldownLeases(leases []KeyCooldownLease, now time.Time) []KeyCooldownLease {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	type item struct {
		lease KeyCooldownLease
		until time.Time
	}
	byKey := make(map[string]item)
	for _, l := range leases {
		until, okTS := parseTaskTimestamp(l.Until)
		if !okTS || !until.After(now) {
			continue
		}
		norm := KeyCooldownLease{
			TaskID:    strings.TrimSpace(l.TaskID),
			StoppedAt: strings.TrimSpace(l.StoppedAt),
			Until:     until.UTC().Format(time.RFC3339),
			Reason:    strings.TrimSpace(l.Reason),
		}
		dedupKey := "anon:" + until.UTC().Truncate(time.Second).Format(time.RFC3339)
		if norm.TaskID != "" {
			dedupKey = "task:" + norm.TaskID
		}
		if cur, exists := byKey[dedupKey]; !exists || until.After(cur.until) {
			byKey[dedupKey] = item{lease: norm, until: until}
		}
	}
	if len(byKey) == 0 {
		return nil
	}
	items := make([]item, 0, len(byKey))
	for _, v := range byKey {
		items = append(items, v)
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].until.Equal(items[j].until) {
			return items[i].until.Before(items[j].until)
		}
		return items[i].lease.TaskID < items[j].lease.TaskID
	})
	if len(items) > MaxSlotsPerJasnaKey*2 {
		items = items[len(items)-MaxSlotsPerJasnaKey*2:]
	}
	out := make([]KeyCooldownLease, 0, len(items))
	for _, it := range items {
		out = append(out, it.lease)
	}
	return out
}

// RecordCooldown records or extends a 15-minute cooldown lease for (keyID, nodeKey) anchored at startedAt.
func (s *JasnaKeyStore) RecordCooldown(keyID, nodeKey, nodeName string, startedAt time.Time, cooldown time.Duration) {
	s.RecordCooldownLease(keyID, nodeKey, nodeName, "", startedAt, cooldown, "")
}

// RecordCooldownLease records one lingering 15-minute license lease anchored at the Jasna video task start time.
func (s *JasnaKeyStore) RecordCooldownLease(keyID, nodeKey, nodeName, taskID string, startedAt time.Time, cooldown time.Duration, reason string) {
	keyID = strings.TrimSpace(keyID)
	canonNode := canonicalSessionKey(nodeKey)
	if keyID == "" || canonNode == "" {
		return
	}
	now := time.Now().UTC()
	if startedAt.IsZero() {
		startedAt = now
	}
	until := startedAt.Add(cooldown)
	taskID = strings.TrimSpace(taskID)

	bk := keyBindingMapKey(keyID, canonNode)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.keys[keyID]; !ok {
		return
	}
	b, existed := s.bindings[bk]
	leases := activeBindingCooldownLeases(b, now)
	if !until.After(now) {
		if existed && len(leases) != len(b.CooldownLeases) {
			if len(leases) == 0 && b.ActivatedAt == "" {
				delete(s.bindings, bk)
			} else {
				b.CooldownLeases = leases
				if len(leases) > 0 {
					b.CooldownUntil = leases[len(leases)-1].Until
				} else {
					b.CooldownUntil = ""
				}
				s.bindings[bk] = b
			}
			_ = s.persistLocked()
		}
		return
	}

	b.KeyID = keyID
	b.NodeKey = canonNode
	if strings.TrimSpace(nodeName) != "" {
		b.NodeName = strings.TrimSpace(nodeName)
	}
	stopISO := startedAt.UTC().Format(time.RFC3339)
	untilISO := until.UTC().Format(time.RFC3339)
	b.LastJasnaStartedAt = stopISO

	updatedExisting := false
	if taskID == "" {
		for i := range leases {
			if leases[i].TaskID != "" {
				continue
			}
			if prevStop, okStop := parseTaskTimestamp(leases[i].StoppedAt); okStop {
				diff := startedAt.Sub(prevStop)
				if diff < 0 {
					diff = -diff
				}
				if diff <= 2*time.Second {
					if prevUntil, okU := parseTaskTimestamp(leases[i].Until); !okU || until.After(prevUntil) {
						leases[i].StoppedAt = stopISO
						leases[i].Until = untilISO
						if strings.TrimSpace(reason) != "" {
							leases[i].Reason = strings.TrimSpace(reason)
						}
					}
					updatedExisting = true
					break
				}
			}
		}
	}
	if !updatedExisting {
		leases = append(leases, KeyCooldownLease{
			TaskID:    taskID,
			StoppedAt: stopISO,
			Until:     untilISO,
			Reason:    strings.TrimSpace(reason),
		})
	}
	leases = mergeKeyCooldownLeases(leases, now)
	b.CooldownLeases = leases
	if len(leases) > 0 {
		b.CooldownUntil = leases[len(leases)-1].Until
	} else {
		b.CooldownUntil = ""
	}
	s.bindings[bk] = b
	_ = s.persistLocked()
}

// ClearCooldown clears all persisted cooldown leases for (keyID, nodeKey).
func (s *JasnaKeyStore) ClearCooldown(keyID, nodeKey string) {
	keyID = strings.TrimSpace(keyID)
	canonNode := canonicalSessionKey(nodeKey)
	if keyID == "" || canonNode == "" {
		return
	}
	bk := keyBindingMapKey(keyID, canonNode)
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bindings[bk]
	if !ok {
		return
	}
	b.CooldownUntil = ""
	b.CooldownLeases = nil
	b.LastJasnaStartedAt = ""
	if b.ActivatedAt == "" {
		delete(s.bindings, bk)
	} else {
		s.bindings[bk] = b
	}
	_ = s.persistLocked()
}

// RecordKeyLimitBlock persists a key-wide 15-minute dispatch protection block after hitting Jasna's
// 3-device / 15-minute runtime limit error (e.g. from unregistered external usage).
func (s *JasnaKeyStore) RecordKeyLimitBlock(keyID, nodeName, reason string, detectedAt time.Time, duration time.Duration) (time.Time, bool) {
	keyID = strings.TrimSpace(keyID)
	if keyID == "" || duration <= 0 {
		return time.Time{}, false
	}
	now := time.Now().UTC()
	if detectedAt.IsZero() {
		detectedAt = now
	}
	until := detectedAt.Add(duration)
	if !until.After(now) {
		return time.Time{}, false
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.keys[keyID]
	if !ok {
		return time.Time{}, false
	}
	if existingUntil, okTS := parseTaskTimestamp(rec.LimitBlockedUntil); okTS && existingUntil.After(now) && !until.After(existingUntil) {
		changedMeta := false
		if strings.TrimSpace(rec.LimitBlockedReason) == "" && strings.TrimSpace(reason) != "" {
			rec.LimitBlockedReason = strings.TrimSpace(reason)
			changedMeta = true
		}
		if strings.TrimSpace(rec.LimitBlockedNode) == "" && strings.TrimSpace(nodeName) != "" {
			rec.LimitBlockedNode = strings.TrimSpace(nodeName)
			changedMeta = true
		}
		if changedMeta {
			s.keys[keyID] = rec
			_ = s.persistLocked()
		}
		return existingUntil, false
	}
	rec.LimitBlockedUntil = until.UTC().Format(time.RFC3339)
	rec.LimitBlockedReason = strings.TrimSpace(reason)
	rec.LimitBlockedNode = strings.TrimSpace(nodeName)
	s.keys[keyID] = rec
	_ = s.persistLocked()
	return until, true
}

// ClearKeyLimitBlock clears any key-wide 15-minute runtime limit protection block for keyID.
func (s *JasnaKeyStore) ClearKeyLimitBlock(keyID string) {
	keyID = strings.TrimSpace(keyID)
	if keyID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.keys[keyID]
	if !ok {
		return
	}
	if rec.LimitBlockedUntil == "" && rec.LimitBlockedReason == "" && rec.LimitBlockedNode == "" {
		return
	}
	rec.LimitBlockedUntil = ""
	rec.LimitBlockedReason = ""
	rec.LimitBlockedNode = ""
	s.keys[keyID] = rec
	_ = s.persistLocked()
}
