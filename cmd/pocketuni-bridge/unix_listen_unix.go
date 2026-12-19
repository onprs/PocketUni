//go:build !windows

package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

func listenAddress(addr string) (net.Listener, func(), error) {
	if strings.HasPrefix(addr, "unix://") {
		sockPath := strings.TrimPrefix(addr, "unix://")
		if sockPath == "" {
			return nil, nil, fmt.Errorf("Unix Socket 路径不能为空")
		}
		if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
			return nil, nil, err
		}
		_ = os.Remove(sockPath)
		ln, err := net.Listen("unix", sockPath)
		if err != nil {
			return nil, nil, err
		}
		_ = os.Chmod(sockPath, 0o600)
		return ln, func() { _ = os.Remove(sockPath) }, nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	return ln, func() {}, nil
}

func isUnixListen(addr string) bool {
	return strings.HasPrefix(addr, "unix://")
}
