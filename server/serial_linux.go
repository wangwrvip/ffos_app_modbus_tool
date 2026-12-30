//go:build linux

package main

import (
	"fmt"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// serial.go 实现基于 Linux termios 的串口打开、配置与带超时读写。
// 仅使用 Go 标准库 syscall，不依赖 cgo，可在 amd64/arm64 上静态交叉编译。
// 非 Linux 平台的占位实现见 serial_other.go。

// SerialPort 封装一个已配置好的串口文件描述符。
type SerialPort struct {
	fd       int
	path     string
	mu       sync.Mutex
	deadline time.Time // 下一次 Read 的截止时间（零值表示阻塞读）
}

// serialTimeoutError 表示串口读超时，实现 net.Error 的 Timeout 接口。
type serialTimeoutError struct{}

// Error 返回超时描述。
func (serialTimeoutError) Error() string { return "serial read timeout" }

// Timeout 返回 true，表示这是一次超时错误。
func (serialTimeoutError) Timeout() bool { return true }

// Temporary 返回 true（临时性超时）。
func (serialTimeoutError) Temporary() bool { return true }

// SetReadDeadline 设置下一次 Read 的截止时间（零值清除超时，回到阻塞读）。
// 参数：t —— 截止时间
// 返回：始终为 nil（接口兼容 net.Conn）
func (p *SerialPort) SetReadDeadline(t time.Time) error {
	p.mu.Lock()
	p.deadline = t
	p.mu.Unlock()
	return nil
}

// Read 从串口读取数据：按当前截止时间做 select 等待，超时返回 serialTimeoutError。
// 参数：b —— 接收缓冲区
// 返回：读到的字节数与错误；有截止时间且到时返回超时错误
func (p *SerialPort) Read(b []byte) (int, error) {
	p.mu.Lock()
	dl := p.deadline
	p.mu.Unlock()
	var tv *syscall.Timeval
	if !dl.IsZero() {
		remain := time.Until(dl)
		if remain <= 0 {
			return 0, serialTimeoutError{}
		}
		t := syscall.NsecToTimeval(remain.Nanoseconds())
		tv = &t
	}
	var rfds syscall.FdSet
	rfds.Bits[p.fd/64] |= 1 << uint(p.fd%64)
	n, err := syscall.Select(p.fd+1, &rfds, nil, nil, tv)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, serialTimeoutError{}
	}
	return syscall.Read(p.fd, b)
}

// validateSerialParams 校验串口参数是否合法（设备非空、波特率支持、数据位 8、
// 校验 N/E/O、停止位 1/2），返回可读错误。
func validateSerialParams(cfg SerialConfig) error {
	if cfg.Device == "" {
		return fmt.Errorf("serial device path is required")
	}
	if _, err := serialSpeed(cfg.Baud); err != nil {
		return err
	}
	if cfg.DataBits != 8 {
		return fmt.Errorf("serial data bits must be 8, got %d", cfg.DataBits)
	}
	switch cfg.Parity {
	case "N", "E", "O":
	default:
		return fmt.Errorf("invalid serial parity %q (want N/E/O)", cfg.Parity)
	}
	if cfg.StopBits != 1 && cfg.StopBits != 2 {
		return fmt.Errorf("serial stop bits must be 1 or 2, got %d", cfg.StopBits)
	}
	return nil
}

// ValidateSerialConfig 是 validateSerialParams 的导出别名，供测试与 API 层复用。
// 参数：cfg —— 串口配置
// 返回：nil 表示合法
func ValidateSerialConfig(cfg SerialConfig) error { return validateSerialParams(cfg) }

// serialSpeed 把波特率映射为 termios 的 Bxxx 常量。
// 参数：baud —— 波特率数值
// 返回：对应常量；不支持的波特率返回错误
func serialSpeed(baud int) (uint32, error) {
	switch baud {
	case 1200:
		return syscall.B1200, nil
	case 2400:
		return syscall.B2400, nil
	case 4800:
		return syscall.B4800, nil
	case 9600:
		return syscall.B9600, nil
	case 19200:
		return syscall.B19200, nil
	case 38400:
		return syscall.B38400, nil
	case 57600:
		return syscall.B57600, nil
	case 115200:
		return syscall.B115200, nil
	default:
		return 0, fmt.Errorf("unsupported serial baud rate: %d", baud)
	}
}

// OpenSerial 打开并配置串口设备（非阻塞读、带超时）。
// 参数：cfg —— 串口配置（设备路径、波特率、数据位、校验、停止位）
// 返回：已配置的 SerialPort；参数非法、设备不存在、权限不足或 ioctl 失败返回错误
func OpenSerial(cfg SerialConfig) (*SerialPort, error) {
	if err := validateSerialParams(cfg); err != nil {
		return nil, err
	}
	// O_NOCTTY：不把串口作为控制终端；O_RDWR：读写双向。
	fd, err := syscall.Open(cfg.Device, syscall.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, fmt.Errorf("open serial device %s: %w", cfg.Device, err)
	}
	port := &SerialPort{fd: fd, path: cfg.Device}
	if err := port.configure(cfg); err != nil {
		_ = port.Close()
		return nil, err
	}
	return port, nil
}

// Linux termios 常量（Go syscall 包未导出，amd64/arm64 同一 asm-generic 口径）。
const (
	cbaudMask  = 0x100F     // CBAUD 波特率字段掩码
	crtsctsBit = 0x80000000 // CRTSCTS 硬件流控位（本实现禁用）
)

// configure 通过 TCGETS/TCSETS 设置 termios 参数：8N1/8E1/8O1/2 停止位、raw 模式、
// 非阻塞读（VMIN=0，VTIME 由 Read 超时通过 select 实现）。
func (p *SerialPort) configure(cfg SerialConfig) error {
	var t syscall.Termios
	// TCGETS = 0x5401（amd64/arm64 同值）
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, uintptr(p.fd),
		uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(&t)), 0, 0, 0); errno != 0 {
		return fmt.Errorf("tcgets %s: %v", p.path, errno)
	}
	speed, err := serialSpeed(cfg.Baud)
	if err != nil {
		return err
	}
	// 设置波特率（Cflag 的低位与 Bxxx 常量组合）
	t.Cflag &^= cbaudMask | syscall.CSIZE | syscall.PARENB | syscall.PARODD | syscall.CSTOPB | crtsctsBit
	t.Cflag |= syscall.CS8 | syscall.CREAD | syscall.CLOCAL | speed
	t.Ispeed = speed
	t.Ospeed = speed
	switch cfg.Parity {
	case "E":
		t.Cflag |= syscall.PARENB
	case "O":
		t.Cflag |= syscall.PARENB | syscall.PARODD
	}
	if cfg.StopBits == 2 {
		t.Cflag |= syscall.CSTOPB
	}
	// raw 模式：关闭规范输入、回显、信号与软件流控；8N1 之外不做任何转换。
	t.Lflag &^= syscall.ICANON | syscall.ECHO | syscall.ISIG | syscall.IEXTEN
	t.Iflag &^= syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	t.Oflag &^= syscall.OPOST
	// 阻塞读：至少 1 字节到达才返回，避免 VMIN=0 时忙等。
	t.Cc[syscall.VMIN] = 1
	t.Cc[syscall.VTIME] = 0
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, uintptr(p.fd),
		uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&t)), 0, 0, 0); errno != 0 {
		return fmt.Errorf("tcsets %s: %v", p.path, errno)
	}
	return nil
}

// Close 关闭串口文件描述符。
func (p *SerialPort) Close() error {
	if p == nil || p.fd < 0 {
		return nil
	}
	err := syscall.Close(p.fd)
	p.fd = -1
	return err
}

// Write 向串口写入数据。
func (p *SerialPort) Write(b []byte) (int, error) {
	return syscall.Write(p.fd, b)
}

// Fd 返回底层文件描述符（测试与调试使用）。
func (p *SerialPort) Fd() int { return p.fd }
