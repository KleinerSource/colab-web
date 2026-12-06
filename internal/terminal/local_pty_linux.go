//go:build linux

package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"unsafe"

	"github.com/coder/websocket"
	"golang.org/x/sys/unix"
)

func openLinuxPTY(rows, cols int) (*os.File, *os.File, error) {
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = ptmx.Close()
		}
	}()

	var unlock int32
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, ptmx.Fd(), unix.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); errno != 0 {
		return nil, nil, errno
	}
	var ptn uint32
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, ptmx.Fd(), unix.TIOCGPTN, uintptr(unsafe.Pointer(&ptn))); errno != 0 {
		return nil, nil, errno
	}

	ptsName := "/dev/pts/" + strconv.Itoa(int(ptn))
	pts, err := os.OpenFile(ptsName, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	_ = resizeLinuxPTY(ptmx, rows, cols)
	cleanup = false
	return ptmx, pts, nil
}

func resizeLinuxPTY(ptmx *os.File, rows, cols int) error {
	if ptmx == nil || rows <= 0 || cols <= 0 {
		return nil
	}
	ws := unix.Winsize{
		Row: uint16(rows),
		Col: uint16(cols),
	}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, ptmx.Fd(), unix.TIOCSWINSZ, uintptr(unsafe.Pointer(&ws)))
	if errno != 0 {
		return errno
	}
	return nil
}

func (b *Bridge) handleLocalWS(
	ctx context.Context,
	cancel context.CancelFunc,
	ws *websocket.Conn,
	nodeName, workDir, tabID string,
	cols, rows int,
	spec terminalLaunchSpec,
	writeWSText func(string),
	writeWSBinary func([]byte),
	sendStatus func(string),
	sendErr func(string),
) {
	sendStatus(fmt.Sprintf("正在打开本机终端 (%s)...", nodeName))

	ptmx, pts, err := openLinuxPTY(rows, cols)
	if err != nil {
		sendErr("打开本机 PTY 失败: " + err.Error())
		_ = ws.Close(websocket.StatusInternalError, "pty open failed")
		return
	}

	persistName, startCmd := buildTerminalStartCommand(tabID, workDir, cols, rows, false, spec)
	cmd := exec.Command("bash", "-lc", startCmd)
	cmd.Stdin = pts
	cmd.Stdout = pts
	cmd.Stderr = pts
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
	}
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")

	if err := cmd.Start(); err != nil {
		_ = pts.Close()
		_ = ptmx.Close()
		sendErr("启动本机 Shell 失败: " + err.Error())
		return
	}
	_ = pts.Close()

	if spec.Mode == "rclone_config" {
		writeWSText(fmt.Sprintf("\x1b[32m已连接本机终端 (%s) [%s]\x1b[0m\r\n", nodeName, persistName))
	} else {
		writeWSText(fmt.Sprintf("\x1b[32m已连接本机终端 (%s) [断线保活会话: %s]\x1b[0m\r\n", nodeName, persistName))
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		buf := make([]byte, 32*1024)
		for {
			n, readErr := ptmx.Read(buf)
			if n > 0 {
				writeWSBinary(buf[:n])
			}
			if readErr != nil {
				return
			}
		}
	}()

	go func() {
		defer cancel()
		for {
			msgType, payload, readErr := ws.Read(ctx)
			if readErr != nil {
				return
			}
			if msgType == websocket.MessageText && len(payload) > 0 && payload[0] == '{' {
				var ctrl wsControlMsg
				if json.Unmarshal(payload, &ctrl) == nil && ctrl.Type != "" {
					switch ctrl.Type {
					case "resize":
						if ctrl.Cols > 0 && ctrl.Rows > 0 {
							_ = resizeLinuxPTY(ptmx, ctrl.Rows, ctrl.Cols)
						}
						continue
					case "input":
						if ctrl.Data != "" {
							_, _ = io.WriteString(ptmx, ctrl.Data)
						}
						continue
					case "ping":
						continue
					}
				}
			}
			if len(payload) > 0 {
				if _, wErr := ptmx.Write(payload); wErr != nil {
					return
				}
			}
		}
	}()

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	select {
	case <-ctx.Done():
		_ = ptmx.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-waitDone
		wg.Wait()
	case waitErr := <-waitDone:
		_ = ptmx.Close()
		wg.Wait()
		if waitErr != nil && !errors.Is(waitErr, io.EOF) {
			sendStatus("本机终端已结束: " + waitErr.Error())
		} else {
			sendStatus("本机终端会话已关闭。")
		}
		cancel()
	}

	_ = ws.Close(websocket.StatusNormalClosure, "session ended")
}
