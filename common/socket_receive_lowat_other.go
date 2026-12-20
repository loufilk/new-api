//go:build !linux

package common

import "net"

func newReceiveLowWaterMarkSocket(net.Conn) (receiveLowWaterMarkSocket, bool) {
	return nil, false
}
