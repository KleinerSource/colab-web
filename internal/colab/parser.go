package colab

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

var (
	// Matches `[name] endpoint | Hardware: X | Shape: Y | Variant: Z[ | Status: W]`
	sessionLineRe = regexp.MustCompile(`^\[([^\]]+)\]\s+(\S+)\s+\|\s+Hardware:\s+([^|]+)\|\s+Shape:\s+([^|]+)\|\s+Variant:\s+([^|]+?)(?:\s+\|\s+Status:\s+(.+))?$`)
	lastExecRe    = regexp.MustCompile(`^\s*Last Execution:\s+(.+?)\s+at\s+(\S+)\s*$`)
	balanceRe     = regexp.MustCompile(`Current balance:\s+([0-9]+(?:\.[0-9]+)?)`)
	rateRe        = regexp.MustCompile(`Usage rate:\s+([0-9]+(?:\.[0-9]+)?)/hr`)
	assignmentsRe = regexp.MustCompile(`Active assignments:\s+([0-9]+)`)
	versionRe     = regexp.MustCompile(`Version:\s+(\S+)`)
)

// RequiredColabScopes are the 4 OAuth scopes required by Colab backends.
var RequiredColabScopes = []string{
	"openid",
	"https://www.googleapis.com/auth/cloud-platform",
	"https://www.googleapis.com/auth/userinfo.email",
	"https://www.googleapis.com/auth/colaboratory",
}

// ParseSessionsOutput parses `colab sessions` stdout into SessionInfo entries.
func ParseSessionsOutput(out string) []SessionInfo {
	var list []SessionInfo
	for _, rawLine := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "[colab]") {
			continue
		}
		m := sessionLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name := strings.TrimSpace(m[1])
		endpoint := strings.TrimSpace(m[2])
		hw := strings.TrimSpace(m[3])
		shape := strings.TrimSpace(m[4])
		variant := strings.TrimSpace(m[5])
		status := strings.TrimSpace(m[6])
		if status == "" {
			status = "ACTIVE"
		}

		acc := hw
		if strings.EqualFold(hw, "CPU") {
			acc = "NONE"
		}

		list = append(list, SessionInfo{
			Name:        name,
			Endpoint:    endpoint,
			Hardware:    hw,
			Accelerator: acc,
			Shape:       shape,
			Variant:     variant,
			Status:      status,
			IsOrphan:    name == "?",
			ConnectURL:  BuildConnectURL("https://colab.research.google.com", endpoint),
		})
	}
	return list
}

// ParseStatusOutput parses `colab status` stdout into SessionInfo entries with status and LastExecution.
func ParseStatusOutput(out string) []SessionInfo {
	var list []SessionInfo
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "[colab]") {
			continue
		}
		if m := sessionLineRe.FindStringSubmatch(trimmed); m != nil {
			name := strings.TrimSpace(m[1])
			endpoint := strings.TrimSpace(m[2])
			hw := strings.TrimSpace(m[3])
			shape := strings.TrimSpace(m[4])
			variant := strings.TrimSpace(m[5])
			rawStatus := strings.TrimSpace(m[6])

			status := rawStatus
			running := ""
			if strings.HasPrefix(rawStatus, "BUSY (") && strings.HasSuffix(rawStatus, ")") {
				status = "BUSY"
				running = strings.TrimSuffix(strings.TrimPrefix(rawStatus, "BUSY ("), ")")
			} else if rawStatus == "" {
				status = "IDLE"
			}

			acc := hw
			if strings.EqualFold(hw, "CPU") {
				acc = "NONE"
			}

			list = append(list, SessionInfo{
				Name:        name,
				Endpoint:    endpoint,
				Hardware:    hw,
				Accelerator: acc,
				Shape:       shape,
				Variant:     variant,
				Status:      status,
				Running:     running,
				IsOrphan:    name == "?",
				ConnectURL:  BuildConnectURL("https://colab.research.google.com", endpoint),
			})
			continue
		}

		if len(list) > 0 {
			if lm := lastExecRe.FindStringSubmatch(rawLine); lm != nil {
				filePart := strings.TrimSpace(lm[1])
				execTime := strings.TrimSpace(lm[2])
				cellPart := ""
				if idx := strings.LastIndex(filePart, " | Cell: "); idx >= 0 {
					cellPart = strings.TrimSpace(filePart[idx+len(" | Cell: "):])
					filePart = strings.TrimSpace(filePart[:idx])
				}
				list[len(list)-1].LastExecution = &LastExecution{
					File: filePart,
					Cell: cellPart,
					Time: execTime,
				}
			}
		}
	}
	return list
}

// ParseUsageOutput parses `colab usage` stdout.
func ParseUsageOutput(out string, alertThreshold float64) (UsageInfo, error) {
	info := UsageInfo{Raw: strings.TrimSpace(out)}
	bm := balanceRe.FindStringSubmatch(out)
	rm := rateRe.FindStringSubmatch(out)
	am := assignmentsRe.FindStringSubmatch(out)
	if bm == nil && rm == nil && am == nil {
		return info, fmt.Errorf("无法解析 colab usage 输出: %q", strings.TrimSpace(out))
	}
	if bm != nil {
		v, err := strconv.ParseFloat(bm[1], 64)
		if err == nil {
			info.Balance = v
		}
	}
	if rm != nil {
		v, err := strconv.ParseFloat(rm[1], 64)
		if err == nil {
			info.UsageRateHourly = v
		}
	}
	if am != nil {
		v, err := strconv.Atoi(am[1])
		if err == nil {
			info.ActiveAssignments = v
		}
	}
	if info.UsageRateHourly > 0 {
		hours := info.Balance / info.UsageRateHourly
		info.EstimatedHoursRemaining = &hours
	}
	if alertThreshold > 0 && info.Balance <= alertThreshold {
		info.LowBalanceAlert = true
	}
	return info, nil
}

// ParseWhoAmIOutput parses `colab whoami` stdout and validates required scopes.
func ParseWhoAmIOutput(out string) WhoAmIInfo {
	info := WhoAmIInfo{
		Scopes:        make([]string, 0),
		MissingScopes: make([]string, 0),
		FixCommand: "gcloud auth application-default login --scopes=openid," +
			"https://www.googleapis.com/auth/cloud-platform," +
			"https://www.googleapis.com/auth/userinfo.email," +
			"https://www.googleapis.com/auth/colaboratory",
	}

	inScopes := false
	for _, rawLine := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "Auth provider:") {
			inScopes = false
			info.AuthProvider = strings.TrimSpace(strings.TrimPrefix(line, "Auth provider:"))
		} else if strings.HasPrefix(line, "Email:") {
			inScopes = false
			info.Email = strings.TrimSpace(strings.TrimPrefix(line, "Email:"))
		} else if strings.HasPrefix(line, "Audience:") {
			inScopes = false
			info.Audience = strings.TrimSpace(strings.TrimPrefix(line, "Audience:"))
		} else if strings.HasPrefix(line, "Expires in:") {
			inScopes = false
			info.ExpiresIn = strings.TrimSpace(strings.TrimPrefix(line, "Expires in:"))
		} else if strings.HasPrefix(line, "Scopes:") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "Scopes:"))
			if rest != "<none>" && rest != "" {
				info.Scopes = append(info.Scopes, rest)
			}
			inScopes = true
		} else if inScopes && strings.HasPrefix(line, "- ") {
			scope := strings.TrimSpace(strings.TrimPrefix(line, "- "))
			if scope != "" {
				info.Scopes = append(info.Scopes, scope)
			}
		}
	}

	scopeSet := make(map[string]bool, len(info.Scopes))
	for _, sc := range info.Scopes {
		scopeSet[sc] = true
	}
	for _, req := range RequiredColabScopes {
		if !scopeSet[req] {
			info.MissingScopes = append(info.MissingScopes, req)
		}
	}

	info.Healthy = info.AuthProvider != "" && len(info.MissingScopes) == 0 &&
		!strings.Contains(info.Email, "<unavailable")
	if !info.Healthy && len(info.MissingScopes) > 0 && info.AuthProvider == "adc" {
		info.Hint = "当前 ADC 凭据缺少 Colab 必需的 Scope，请执行下方的 gcloud 命令重新授权。"
	}
	return info
}

// ParseLSOutput parses `colab ls` stdout into FileEntry items.
func ParseLSOutput(basePath string, out string) []FileEntry {
	cleanBase := NormalizeRemotePath(basePath)
	entries := make([]FileEntry, 0)
	for _, rawLine := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "[colab]") {
			continue
		}
		isDir := strings.HasSuffix(line, "/")
		name := strings.TrimSuffix(line, "/")
		if name == "" {
			continue
		}
		entryPath := path.Join(cleanBase, name)
		if !strings.HasPrefix(entryPath, "/") {
			entryPath = "/" + entryPath
		}
		entries = append(entries, FileEntry{
			Name:  name,
			Path:  entryPath,
			IsDir: isDir,
		})
	}
	return entries
}

// ParseVersionOutput extracts the CLI version string from `colab version`.
func ParseVersionOutput(out string) string {
	if m := versionRe.FindStringSubmatch(out); m != nil {
		return strings.TrimSpace(m[1])
	}
	return strings.TrimSpace(out)
}

// BuildConnectURL builds the exact Colab browser attachment URL matching `colab url`.
func BuildConnectURL(host, endpoint string) string {
	hostClean := strings.TrimRight(strings.TrimSpace(host), "/")
	if hostClean == "" {
		hostClean = "https://colab.research.google.com"
	}
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return ""
	}
	backendPath := "/tun/m/" + endpoint
	dbuValue := url.QueryEscape(backendPath)
	fragmentValue := hostClean + backendPath
	return fmt.Sprintf("%s/notebooks/empty.ipynb?dbu=%s#datalabBackendUrl=%s", hostClean, dbuValue, fragmentValue)
}

// NormalizeRemotePath normalizes a remote VM path (defaults to /content).
func NormalizeRemotePath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if p == "" || p == "content" || p == "/content" {
		return "/content"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	cleaned := path.Clean(p)
	if cleaned == "." {
		return "/content"
	}
	return cleaned
}
