package colab

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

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

// ListLocalSessionNames returns sorted non-empty session names stored in local sessions.json.
func ListLocalSessionNames(sessionsPath string) []string {
	m, err := loadLocalSessions(sessionsPath)
	if err != nil || len(m) == 0 {
		return nil
	}
	names := make([]string, 0, len(m))
	for k := range m {
		if k != "" {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	return names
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
