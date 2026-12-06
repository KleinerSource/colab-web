//go:build !linux

package terminal

import (
	"context"
	"runtime"

	"github.com/coder/websocket"
)

func (b *Bridge) handleLocalWS(
	_ context.Context,
	_ context.CancelFunc,
	ws *websocket.Conn,
	_ string,
	_ string,
	_ string,
	_ int,
	_ int,
	_ terminalLaunchSpec,
	_ func(string),
	_ func([]byte),
	_ func(string),
	sendErr func(string),
) {
	sendErr("本机 GPU 终端仅支持在 Linux 宿主机上直接运行（当前系统：" + runtime.GOOS + "）。")
	_ = ws.Close(websocket.StatusNormalClosure, "unsupported os")
}
