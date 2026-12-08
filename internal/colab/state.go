package colab

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var localSessionsFileMu sync.Mutex

// localSessionState mirrors ~/.config/colab-cli/sessions.json.
// Token is read internally if ever needed for diagnostics, but MUST NEVER be returned via API.
type localSessionState struct {
	Name           string     `json:"name"`
	Token          string     `json:"token"`
	URL            string     `json:"url"`
	Endpoint       string     `json:"endpoint"`
	TokenExpiresAt *time.Time `json:"token_expires_at"`
	Variant        string     `json:"variant"`
	Accelerator    string     `json:"accelerator"`
	MachineShape   string     `json:"machine_shape"`
	KernelID       string     `json:"kernel_id"`
	SessionID      string     `json:"session_id"`
	LastExecution  []any      `json:"last_execution"`
	Running        string     `json:"running"`
}

// cliSettings mirrors ~/.config/colab-cli/settings.json.
type cliSettings struct {
	UpdateURL         string `json:"update_url"`
	LastCheck         string `json:"last_check"`
	EnableUpdateCheck bool   `json:"enable_update_check"`
	LatestVersion     string `json:"latest_version"`
}

func loadLocalSessions(path string) (map[string]localSessionState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]localSessionState{}, nil
		}
		return nil, err
	}
	if strings.TrimSpace(string(data)) == "" {
		return map[string]localSessionState{}, nil
	}
	var out map[string]localSessionState
	if err := json.Unmarshal(data, &out); err != nil {
		return map[string]localSessionState{}, err
	}
	if out == nil {
		out = map[string]localSessionState{}
	}
	return out, nil
}

func saveLocalSessionsAtomic(path string, sessions map[string]localSessionState) error {
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		return errors.New("未找到本地 sessions.json 路径")
	}
	dir := filepath.Dir(cleanPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if sessions == nil {
		sessions = map[string]localSessionState{}
	}
	data, err := json.MarshalIndent(sessions, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmpFile, err := os.CreateTemp(dir, ".sessions-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, cleanPath); err != nil {
		_ = os.Remove(cleanPath)
		if err2 := os.Rename(tmpPath, cleanPath); err2 != nil {
			return err2
		}
	}
	cleanupTmp = false
	return nil
}

func upsertLocalSession(path string, state localSessionState) error {
	localSessionsFileMu.Lock()
	defer localSessionsFileMu.Unlock()

	sessions, err := loadLocalSessions(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if sessions == nil {
		sessions = map[string]localSessionState{}
	}
	sessions[state.Name] = state
	return saveLocalSessionsAtomic(path, sessions)
}

func clearLocalSessionRunningIfMatch(path, sessionName, expectedRunning string) error {
	name := strings.TrimSpace(sessionName)
	expected := strings.TrimSpace(expectedRunning)
	if strings.TrimSpace(path) == "" || name == "" || expected == "" {
		return nil
	}
	localSessionsFileMu.Lock()
	defer localSessionsFileMu.Unlock()

	sessions, err := loadLocalSessions(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	st, ok := sessions[name]
	if !ok || strings.TrimSpace(st.Running) != expected {
		return nil
	}
	st.Running = ""
	sessions[name] = st
	return saveLocalSessionsAtomic(path, sessions)
}

func deleteLocalSessionByEndpoint(path, endpoint string) ([]string, error) {
	ep := strings.TrimSpace(endpoint)
	if strings.TrimSpace(path) == "" || ep == "" {
		return nil, nil
	}
	localSessionsFileMu.Lock()
	defer localSessionsFileMu.Unlock()

	sessions, err := loadLocalSessions(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var removed []string
	for name, st := range sessions {
		if strings.TrimSpace(st.Endpoint) == ep {
			delete(sessions, name)
			removed = append(removed, name)
		}
	}
	if len(removed) == 0 {
		return nil, nil
	}
	sort.Strings(removed)
	if err := saveLocalSessionsAtomic(path, sessions); err != nil {
		return nil, err
	}
	return removed, nil
}

// HasLocalSession reports whether name currently exists in the CLI's local sessions.json.
func HasLocalSession(sessionsPath, name string) bool {
	if name == "" {
		return false
	}
	m, err := loadLocalSessions(sessionsPath)
	if err != nil {
		return false
	}
	_, ok := m[name]
	return ok
}

// ListLocalSessionNamesStrict returns sorted non-empty session names stored in local sessions.json,
// returning an error if reading or parsing an existing sessions.json fails.
// It retries once after a short delay when encountering transient empty/partial reads during
// concurrent writes (e.g. `colab status` updating sessions.json on Windows).
func ListLocalSessionNamesStrict(sessionsPath string) ([]string, error) {
	readAndParse := func() ([]byte, map[string]localSessionState, error) {
		data, err := os.ReadFile(sessionsPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, map[string]localSessionState{}, nil
			}
			return nil, nil, err
		}
		if strings.TrimSpace(string(data)) == "" {
			return data, map[string]localSessionState{}, nil
		}
		var out map[string]localSessionState
		if err := json.Unmarshal(data, &out); err != nil {
			return data, nil, err
		}
		if out == nil {
			out = map[string]localSessionState{}
		}
		return data, out, nil
	}

	data, m, err := readAndParse()
	if err != nil || (data != nil && strings.TrimSpace(string(data)) == "") {
		time.Sleep(50 * time.Millisecond)
		_, m, err = readAndParse()
	}
	if err != nil {
		return nil, err
	}
	if len(m) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(m))
	for k := range m {
		if k != "" {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	return names, nil
}

// ListLocalSessionNames returns sorted non-empty session names stored in local sessions.json.
func ListLocalSessionNames(sessionsPath string) []string {
	names, _ := ListLocalSessionNamesStrict(sessionsPath)
	return names
}

// ListLocalSessionEndpoints returns the set of non-empty Endpoint strings currently recorded in local sessions.json.
func ListLocalSessionEndpoints(sessionsPath string) map[string]struct{} {
	out := make(map[string]struct{})
	m, err := loadLocalSessions(sessionsPath)
	if err != nil || len(m) == 0 {
		return out
	}
	for _, st := range m {
		if ep := strings.TrimSpace(st.Endpoint); ep != "" {
			out[ep] = struct{}{}
		}
	}
	return out
}

// GetLocalSessionProxy returns the internal Colab runtime proxy URL and token for name from sessions.json.
// The token must NEVER be exposed over any external API response.
func GetLocalSessionProxy(sessionsPath, name string) (proxyURL, token string, ok bool) {
	if strings.TrimSpace(name) == "" {
		return "", "", false
	}
	m, err := loadLocalSessions(sessionsPath)
	if err != nil {
		return "", "", false
	}
	st, exists := m[name]
	if !exists {
		return "", "", false
	}
	proxyURL = strings.TrimSpace(st.URL)
	token = strings.TrimSpace(st.Token)
	return proxyURL, token, proxyURL != "" && token != ""
}

func loadCLISettings(configDir string) (cliSettings, error) {
	p := filepath.Join(configDir, "settings.json")
	data, err := os.ReadFile(p)
	if err != nil {
		return cliSettings{}, err
	}
	var s cliSettings
	if err := json.Unmarshal(data, &s); err != nil {
		return cliSettings{}, err
	}
	return s, nil
}

func parseLastExecutionTuple(tuple []any) *LastExecution {
	if len(tuple) < 3 {
		return nil
	}
	fileStr, _ := tuple[0].(string)
	cellStr, _ := tuple[1].(string)
	timeStr, _ := tuple[2].(string)
	if fileStr == "" && timeStr == "" {
		return nil
	}
	return &LastExecution{
		File: fileStr,
		Cell: cellStr,
		Time: timeStr,
	}
}

func shapeDisplayLabel(machineShape string) string {
	switch strings.ToUpper(strings.TrimSpace(machineShape)) {
	case "HIGH_RAM", "HIGHMEM", "HIGH-MEM":
		return "High-RAM"
	case "STANDARD", "":
		return "Standard"
	default:
		return machineShape
	}
}

func hardwareLabel(acc string) string {
	u := strings.ToUpper(strings.TrimSpace(acc))
	if u == "" || u == "NONE" {
		return "CPU"
	}
	return u
}
