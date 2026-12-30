//go:build !linux

package main

import (
	"errors"
	"time"
)

// serial_other.go 为非 Linux 平台提供占位实现：串口访问仅支持 Linux。

// SerialPort 是串口占位类型（非 Linux 平台不可用）。
type SerialPort struct{}

// ValidateSerialConfig 在非 Linux 平台只校验参数范围，不打开设备。
func ValidateSerialConfig(cfg SerialConfig) error {
	if cfg.Device == "" {
		return errors.New("serial device path is required")
	}
	return nil
}

// OpenSerial 在非 Linux 平台始终返回错误。
func OpenSerial(cfg SerialConfig) (*SerialPort, error) {
	return nil, errors.New("serial port is only supported on linux")
}

// Close 占位实现。
func (p *SerialPort) Close() error { return nil }

// Write 占位实现。
func (p *SerialPort) Write(b []byte) (int, error) {
	return 0, errors.New("serial port is only supported on linux")
}

// Read 占位实现。
func (p *SerialPort) Read(b []byte) (int, error) {
	return 0, errors.New("serial port is only supported on linux")
}

// SetReadDeadline 占位实现（接口兼容）。
func (p *SerialPort) SetReadDeadline(t time.Time) error { return nil }

// Fd 占位实现。
func (p *SerialPort) Fd() int { return -1 }
