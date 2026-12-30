package main

import (
	"net"
	"strconv"
	"testing"
)

// freePort 申请一个临时空闲 TCP 端口（测试辅助）。
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen temp port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// itoa 把端口号转为十进制字符串（测试辅助）。
func itoa(n int) string { return strconv.Itoa(n) }
