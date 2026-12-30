package main

import (
	"sync"
	"time"
)

// logbuf.go 提供通讯日志的内存环形缓冲：记录从站/主站的每一条收发帧，
// 最多保留固定条数（默认 1000），供页面查询与清空。

// LogEntry 是一条通讯日志。
type LogEntry struct {
	Time      time.Time `json:"time"`      // 记录时间
	Direction string    `json:"direction"` // "rx"（收到）或 "tx"（发出）
	Transport string    `json:"transport"` // 传输方式：tcp / rtu / rtu_over_tcp / ascii
	UnitID    byte      `json:"unitId"`    // 单元 ID
	Function  byte      `json:"function"`  // 功能码（异常响应已去掉高位）
	Summary   string    `json:"summary"`   // 可读摘要
	Raw       []byte    `json:"raw"`       // 原始帧字节
}

// LogBuffer 是带锁的环形日志缓冲。
type LogBuffer struct {
	mu      sync.Mutex
	entries []LogEntry
	limit   int
}

// NewLogBuffer 创建容量为 limit 的日志缓冲；limit <= 0 时使用 1000。
// 参数：limit —— 最大保留条数
// 返回：初始化的 LogBuffer
func NewLogBuffer(limit int) *LogBuffer {
	if limit <= 0 {
		limit = 1000
	}
	return &LogBuffer{limit: limit}
}

// Add 追加一条日志，超出容量时丢弃最旧的一条。
// 参数：entry —— 日志条目（Raw 会被复制以避免后续修改）
func (b *LogBuffer) Add(entry LogEntry) {
	if entry.Time.IsZero() {
		entry.Time = time.Now()
	}
	entry.Raw = append([]byte(nil), entry.Raw...)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries = append(b.entries, entry)
	if len(b.entries) > b.limit {
		b.entries = b.entries[len(b.entries)-b.limit:]
	}
}

// List 返回最近 limit 条日志（按时间先后顺序）；limit <= 0 表示返回全部。
// 参数：limit —— 最多返回条数
// 返回：日志副本切片
func (b *LogBuffer) List(limit int) []LogEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	start := 0
	if limit > 0 && len(b.entries) > limit {
		start = len(b.entries) - limit
	}
	out := make([]LogEntry, len(b.entries)-start)
	copy(out, b.entries[start:])
	return out
}

// Len 返回当前日志条数。
func (b *LogBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.entries)
}

// Clear 清空日志。
func (b *LogBuffer) Clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries = nil
}
