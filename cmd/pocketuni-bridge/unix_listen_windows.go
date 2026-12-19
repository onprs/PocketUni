//go:build windows

package main

import (
	"fmt"
	"net"
	"strings"
)

func listenAddress(addr string) (net.Listener, func(), error) {
	if strings.HasPrefix(addr, "unix://") {
		return nil, nil, fmt.Errorf("Windows 暂不支持 unix:// 监听地址，请使用 127.0.0.1:<端口>")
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
