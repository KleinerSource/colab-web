//go:build !linux

package transport

import (
	"context"
	"errors"
	"io"
	"runtime"
	"time"

	"jasna-studio/internal/nodes"
	"jasna-studio/internal/sshpool"
)

var errLocalLinuxOnly = errors.New("本机 GPU 节点仅支持在 Linux 系统上直接运行，当前宿主系统为 " + runtime.GOOS)

func execLocalShell(_ context.Context, _ string, _ io.Reader) (string, string, error) {
	return "", "", errLocalLinuxOnly
}

func execLocalBinary(_ context.Context, _ string, _ []string, _ io.Reader) (string, string, error) {
	return "", "", errLocalLinuxOnly
}

func openLocalCommandStream(_ context.Context, _ string) (*sshpool.CommandStream, error) {
	return nil, errLocalLinuxOnly
}

func openLocalBinaryStream(_ context.Context, _ string, _ []string) (*sshpool.CommandStream, error) {
	return nil, errLocalLinuxOnly
}

func openLocalReadStream(_ string) (int64, io.ReadCloser, func(), error) {
	return 0, nil, nil, errLocalLinuxOnly
}

func openLocalWriteStream(_ context.Context, _ string, _ io.Reader) error {
	return errLocalLinuxOnly
}

func probeLocalNode(_ context.Context) (nodes.ProbeSummary, error) {
	return nodes.ProbeSummary{
		Online:      false,
		OSInfo:      runtime.GOOS + "/" + runtime.GOARCH,
		Arch:        runtime.GOARCH,
		Error:       errLocalLinuxOnly.Error(),
		ProbedAtSec: time.Now().Unix(),
	}, errLocalLinuxOnly
}
