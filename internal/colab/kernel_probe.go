package colab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"jasna-studio/internal/config"
)

// RuntimeKernelProbe captures live Jupyter kernel status returned by `<proxyURL>/api/kernels`.
type RuntimeKernelProbe struct {
	OK           bool
	Status       string
	KernelID     string
	LastActivity *time.Time
	Connections  int
}

type rawJupyterKernel struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ExecutionState string `json:"execution_state"`
	LastActivity   string `json:"last_activity"`
	Connections    int    `json:"connections"`
}

func parseKernelTimestamp(raw string) *time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if ts, err := time.Parse(layout, s); err == nil {
			utc := ts.UTC()
			return &utc
		}
	}
	return nil
}

func normalizeKernelExecutionState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "busy":
		return ColabKernelStatusBusy
	case "starting":
		return ColabKernelStatusStarting
	case "idle":
		return ColabKernelStatusIdle
	default:
		return ""
	}
}

// parseJupyterKernelsPayload parses Jupyter `/api/kernels` JSON (array or single object) into RuntimeKernelProbe.
func parseJupyterKernelsPayload(body []byte) (RuntimeKernelProbe, error) {
	clean := stripXSSIPrefix(body)
	if len(clean) == 0 {
		return RuntimeKernelProbe{}, errors.New("empty kernels payload")
	}

	var kernels []rawJupyterKernel
	if bytes.HasPrefix(clean, []byte("[")) {
		if err := json.Unmarshal(clean, &kernels); err != nil {
			return RuntimeKernelProbe{}, err
		}
	} else {
		var single rawJupyterKernel
		if err := json.Unmarshal(clean, &single); err != nil {
			return RuntimeKernelProbe{}, err
		}
		if strings.TrimSpace(single.ID) == "" && strings.TrimSpace(single.ExecutionState) == "" && strings.TrimSpace(single.LastActivity) == "" {
			return RuntimeKernelProbe{}, errors.New("unexpected kernels payload")
		}
		kernels = []rawJupyterKernel{single}
	}

	if len(kernels) == 0 {
		return RuntimeKernelProbe{
			OK:     true,
			Status: ColabKernelStatusNoKernel,
		}, nil
	}

	out := RuntimeKernelProbe{
		OK:     true,
		Status: ColabKernelStatusIdle,
	}

	var (
		hasBusy      bool
		hasStarting  bool
		busyID       string
		busyActivity *time.Time
		latestID     string
		latestAct    *time.Time
		fallbackID   string
	)

	for _, k := range kernels {
		out.Connections += k.Connections
		kid := strings.TrimSpace(k.ID)
		if fallbackID == "" && kid != "" {
			fallbackID = kid
		}
		act := parseKernelTimestamp(k.LastActivity)
		if act != nil && (latestAct == nil || act.After(*latestAct)) {
			latestAct = act
			if kid != "" {
				latestID = kid
			}
		}

		switch normalizeKernelExecutionState(k.ExecutionState) {
		case ColabKernelStatusBusy:
			hasBusy = true
			if busyID == "" && kid != "" {
				busyID = kid
			}
			if act != nil && (busyActivity == nil || act.After(*busyActivity)) {
				busyActivity = act
				if kid != "" {
					busyID = kid
				}
			}
		case ColabKernelStatusStarting:
			hasStarting = true
		}
	}

	switch {
	case hasBusy:
		out.Status = ColabKernelStatusBusy
		out.KernelID = busyID
		if busyActivity != nil {
			out.LastActivity = busyActivity
		} else {
			out.LastActivity = latestAct
		}
	case hasStarting:
		out.Status = ColabKernelStatusStarting
		out.LastActivity = latestAct
	default:
		out.Status = ColabKernelStatusIdle
		out.LastActivity = latestAct
	}

	if out.KernelID == "" {
		if latestID != "" {
			out.KernelID = latestID
		} else {
			out.KernelID = fallbackID
		}
	}
	return out, nil
}

func (s *Service) buildKernelProbeHTTPClient(acc config.AccountProfile, targetURL string) *http.Client {
	if u, err := url.Parse(strings.TrimSpace(targetURL)); err == nil {
		host := strings.ToLower(u.Hostname())
		if host == "127.0.0.1" || host == "localhost" || host == "::1" {
			return &http.Client{Timeout: 5 * time.Second}
		}
	}
	if s != nil && s.store != nil {
		if c, err := s.store.BuildHTTPClientForAccount(acc.ID, 5*time.Second); err == nil && c != nil {
			return c
		}
	}
	return &http.Client{Timeout: 5 * time.Second}
}

func (s *Service) probeRuntimeKernel(ctx context.Context, acc config.AccountProfile, proxyURL, token string) RuntimeKernelProbe {
	base := strings.TrimRight(strings.TrimSpace(proxyURL), "/")
	tok := strings.TrimSpace(token)
	if base == "" || tok == "" {
		return RuntimeKernelProbe{}
	}

	targetURL := base + "/api/kernels"
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return RuntimeKernelProbe{}
	}
	req.Header.Set("X-Colab-Runtime-Proxy-Token", tok)
	req.Header.Set("X-Colab-Client-Agent", "colab-cli")
	req.Header.Set("Accept", "application/json")

	client := s.buildKernelProbeHTTPClient(acc, targetURL)
	resp, err := client.Do(req)
	if err != nil {
		return RuntimeKernelProbe{}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return RuntimeKernelProbe{}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return RuntimeKernelProbe{}
	}
	probe, err := parseJupyterKernelsPayload(body)
	if err != nil {
		return RuntimeKernelProbe{}
	}
	return probe
}

func (s *Service) interruptRuntimeKernel(ctx context.Context, acc config.AccountProfile, proxyURL, token, kernelID string) error {
	base := strings.TrimRight(strings.TrimSpace(proxyURL), "/")
	tok := strings.TrimSpace(token)
	if base == "" || tok == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	kid := strings.TrimSpace(kernelID)
	if kid == "" {
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		probe := s.probeKernelForAccount(probeCtx, acc, base, tok)
		cancel()
		kid = strings.TrimSpace(probe.KernelID)
		if kid == "" {
			return nil
		}
	}

	targetURL := base + "/api/kernels/" + url.PathEscape(kid) + "/interrupt"
	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Colab-Runtime-Proxy-Token", tok)
	req.Header.Set("X-Colab-Client-Agent", "colab-cli")

	client := s.buildKernelProbeHTTPClient(acc, targetURL)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK, http.StatusAccepted, http.StatusNotFound:
		return nil
	default:
		return fmt.Errorf("interrupt kernel HTTP %d", resp.StatusCode)
	}
}
