package main

import "testing"

// TestCRC16ModbusStandardVectors 用标准 Modbus 向量验证 CRC16 计算。
// 返回的 uint16 中低字节在前发送（AppendCRC 负责字节序）。
func TestCRC16ModbusStandardVectors(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want uint16
	}{
		{"read holding regs 0x0000 qty 10", []byte{0x01, 0x03, 0x00, 0x00, 0x00, 0x0A}, 0xCDC5},
		{"read coils", []byte{0x01, 0x01, 0x00, 0x00, 0x00, 0x08}, 0xCC3D},
		{"write single reg", []byte{0x01, 0x06, 0x00, 0x01, 0x00, 0x03}, 0x0B98},
		{"single byte", []byte{0x01}, 0x807E},
		{"ascii 123456789 check value", []byte("123456789"), 0x4B37},
		{"empty", []byte{}, 0xFFFF},
	}
	for _, tc := range cases {
		if got := CRC16Modbus(tc.data); got != tc.want {
			t.Errorf("%s: CRC16Modbus(% X) = %04X, want %04X", tc.name, tc.data, got, tc.want)
		}
	}
}

// TestAppendCRC 验证在数据后追加低字节在前的 CRC，并能被校验函数识别。
func TestAppendCRC(t *testing.T) {
	data := []byte{0x01, 0x03, 0x00, 0x00, 0x00, 0x0A}
	frame := AppendCRC(data)
	if len(frame) != len(data)+2 {
		t.Fatalf("frame len = %d, want %d", len(frame), len(data)+2)
	}
	if frame[len(data)] != 0xC5 || frame[len(data)+1] != 0xCD {
		t.Fatalf("CRC bytes = %02X %02X, want C5 CD", frame[len(data)], frame[len(data)+1])
	}
	if !CheckCRC(frame) {
		t.Fatal("CheckCRC(frame) = false, want true")
	}
}

// TestCheckCRCRejectsCorruption 验证坏帧与过短帧被拒绝。
func TestCheckCRCRejectsCorruption(t *testing.T) {
	frame := AppendCRC([]byte{0x01, 0x03, 0x00, 0x00, 0x00, 0x01})
	bad := append([]byte{}, frame...)
	bad[1] ^= 0xFF
	if CheckCRC(bad) {
		t.Fatal("CheckCRC(bad) = true, want false")
	}
	if CheckCRC([]byte{0x01}) {
		t.Fatal("CheckCRC(1 byte) = true, want false")
	}
	if CheckCRC([]byte{}) {
		t.Fatal("CheckCRC(empty) = true, want false")
	}
}

// TestLRCStandardVectors 验证 LRC（Modbus ASCII 校验）标准向量。
func TestLRCStandardVectors(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want byte
	}{
		{"read holding regs 0x0000 qty 10", []byte{0x01, 0x03, 0x00, 0x00, 0x00, 0x0A}, 0xF2},
		{"read coils", []byte{0x01, 0x01, 0x00, 0x00, 0x00, 0x08}, 0xF6},
		{"empty", []byte{}, 0x00},
	}
	for _, tc := range cases {
		if got := LRC(tc.data); got != tc.want {
			t.Errorf("%s: LRC(% X) = %02X, want %02X", tc.name, tc.data, got, tc.want)
		}
	}
}

// TestCheckLRC 验证 ASCII 帧 LRC 校验：正确帧通过，破坏任意字节后失败。
func TestCheckLRC(t *testing.T) {
	body := []byte{0x01, 0x03, 0x00, 0x00, 0x00, 0x01}
	lrc := LRC(body)
	if !CheckLRC(append(append([]byte{}, body...), lrc)) {
		t.Fatal("CheckLRC(valid) = false, want true")
	}
	bad := append(append([]byte{}, body...), lrc^0xFF)
	if CheckLRC(bad) {
		t.Fatal("CheckLRC(bad) = true, want false")
	}
	if CheckLRC([]byte{0x01}) {
		t.Fatal("CheckLRC(1 byte) = true, want false")
	}
}
