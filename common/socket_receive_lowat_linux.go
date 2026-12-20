//go:build linux

package common

import (
	"net"
	"syscall"
)

type linuxReceiveLowWaterMarkSocket struct {
	// Capture RawConn once. Each body Read only uses Control on this handle.
	raw syscall.RawConn
}

func newReceiveLowWaterMarkSocket(conn net.Conn) (receiveLowWaterMarkSocket, bool) {
	tcpConn, ok := conn.(*net.TCPConn)
	if !ok {
		return nil, false
	}
	raw, err := tcpConn.SyscallConn()
	if err != nil {
		return nil, false
	}
	return linuxReceiveLowWaterMarkSocket{raw: raw}, true
}

func (s linuxReceiveLowWaterMarkSocket) set(value int) error {
	var setErr error
	if err := s.raw.Control(func(fd uintptr) {
		setErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVLOWAT, value)
	}); err != nil {
		return err
	}
	return setErr
}
