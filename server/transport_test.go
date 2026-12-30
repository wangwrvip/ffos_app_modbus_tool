package main

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"
)

// TestBuildParseMBAPFrame 验证 Modbus TCP MBAP 帧的构造与解析（事务 ID、协议 ID、长度、单元 ID）。
func TestBuildParseMBAPFrame(t *testing.T) {
	pdu := []byte{0x03, 0x00, 0x00, 0x00, 0x0A}
	frame := BuildMBAPFrame(0x1234, 0x01, pdu)
	// 7 字节 MBAP：TxID 0x1234、ProtocolID 0x0000、Length = 1(unit) + 5(pdu) = 6、UnitID 0x01
	want := []byte{0x12, 0x34, 0x00, 0x00, 0x00, 0x06, 0x01, 0x03, 0x00, 0x00, 0x00, 0x0A}
	if !bytes.Equal(frame, want) {
		t.Fatalf("frame = % X, want % X", frame, want)
	}
	hdr, err := ParseMBAPHeader(frame[:7])
	if err != nil {
		t.Fatalf("ParseMBAPHeader error: %v", err)
	}
	if hdr.TxID != 0x1234 || hdr.ProtocolID != 0 || hdr.Length != 6 || hdr.UnitID != 1 {
		t.Fatalf("hdr = %+v", hdr)
	}
}

// TestParseMBAPHeaderRejectsBad 验证 MBAP 头长度不足、协议 ID 非 0、长度越界被拒绝。
func TestParseMBAPHeaderRejectsBad(t *testing.T) {
	cases := []struct {
		name string
		hdr  []byte
	}{
		{"too short", []byte{0x00, 0x01, 0x00}},
		{"bad protocol id", []byte{0x00, 0x01, 0x00, 0x01, 0x00, 0x02, 0x01}},
		{"length too small", []byte{0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x01}},
		{"length too large", []byte{0x00, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01}},
	}
	for _, tc := range cases {
		if _, err := ParseMBAPHeader(tc.hdr); err == nil {
			t.Errorf("%s: ParseMBAPHeader(% X) err = nil, want error", tc.name, tc.hdr)
		}
	}
}

// TestBuildParseRTUFrame 验证 RTU 帧（单元 ID + PDU + CRC16）的构造与解析。
func TestBuildParseRTUFrame(t *testing.T) {
	pdu := []byte{0x03, 0x00, 0x00, 0x00, 0x01}
	frame := BuildRTUFrame(0x01, pdu)
	if len(frame) != 1+len(pdu)+2 {
		t.Fatalf("frame len = %d", len(frame))
	}
	if !CheckCRC(frame) {
		t.Fatalf("frame CRC invalid: % X", frame)
	}
	unit, gotPDU, err := ParseRTUFrame(frame)
	if err != nil {
		t.Fatalf("ParseRTUFrame error: %v", err)
	}
	if unit != 0x01 || !bytes.Equal(gotPDU, pdu) {
		t.Fatalf("unit=%d pdu=% X, want 1 % X", unit, gotPDU, pdu)
	}
}

// TestParseRTUFrameRejectsBad 验证坏 CRC 与过短帧被拒绝。
func TestParseRTUFrameRejectsBad(t *testing.T) {
	frame := BuildRTUFrame(0x01, []byte{0x03, 0x00, 0x00, 0x00, 0x01})
	bad := append([]byte{}, frame...)
	bad[len(bad)-1] ^= 0xFF
	if _, _, err := ParseRTUFrame(bad); err == nil {
		t.Fatal("ParseRTUFrame(bad CRC) err = nil, want error")
	}
	if _, _, err := ParseRTUFrame([]byte{0x01, 0x03}); err == nil {
		t.Fatal("ParseRTUFrame(short) err = nil, want error")
	}
}

// TestBuildParseASCIIFrame 验证 ASCII 帧（: + 十六进制 + LRC + CRLF）的构造与解析。
func TestBuildParseASCIIFrame(t *testing.T) {
	pdu := []byte{0x03, 0x00, 0x00, 0x00, 0x01}
	frame := BuildASCIIFrame(0x01, pdu)
	if frame[0] != ':' || !bytes.HasSuffix(frame, []byte("\r\n")) {
		t.Fatalf("ASCII frame = %q", frame)
	}
	// 内容为 01 03 00 00 00 01 + LRC 大写十六进制
	if !bytes.Equal(frame, []byte(":010300000001FB\r\n")) {
		t.Fatalf("ASCII frame = %q, want :010300000001FB\\r\\n", frame)
	}
	unit, gotPDU, err := ParseASCIIFrame(frame)
	if err != nil {
		t.Fatalf("ParseASCIIFrame error: %v", err)
	}
	if unit != 0x01 || !bytes.Equal(gotPDU, pdu) {
		t.Fatalf("unit=%d pdu=% X", unit, gotPDU)
	}
}

// TestParseASCIIFrameRejectsBad 验证坏 LRC、缺冒号/CRLF、非十六进制字符被拒绝。
func TestParseASCIIFrameRejectsBad(t *testing.T) {
	cases := []struct {
		name  string
		frame []byte
	}{
		{"missing colon", []byte("010300000001FB\r\n")},
		{"missing crlf", []byte(":010300000001FB")},
		{"bad lrc", []byte(":01030000000100\r\n")},
		{"odd hex", []byte(":010\r\n")},
		{"non hex", []byte(":01ZZ\r\n")},
		{"too short", []byte(":\r\n")},
	}
	for _, tc := range cases {
		if _, _, err := ParseASCIIFrame(tc.frame); err == nil {
			t.Errorf("%s: ParseASCIIFrame(%q) err = nil, want error", tc.name, tc.frame)
		}
	}
}

// TestReadASCIIFrame 验证从流中按 CRLF 分帧读取 ASCII 帧。
func TestReadASCIIFrame(t *testing.T) {
	body := []byte("leading noise")
	body = append(body, BuildASCIIFrame(0x01, []byte{0x03, 0x00, 0x00, 0x00, 0x01})...)
	body = append(body, BuildASCIIFrame(0x02, []byte{0x03, 0x00, 0x01, 0x00, 0x02})...)
	r := bytes.NewReader(body)
	// 读到冒号前的东西应丢弃；flush 后逐帧读取
	frame1, err := ReadASCIIFrame(r)
	if err != nil {
		t.Fatalf("ReadASCIIFrame #1 error: %v", err)
	}
	if !bytes.HasPrefix(frame1, []byte(":")) {
		t.Fatalf("frame1 = %q, want prefix ':'", frame1)
	}
	unit, pdu, err := ParseASCIIFrame(frame1)
	if err != nil || unit != 0x01 || !bytes.Equal(pdu, []byte{0x03, 0x00, 0x00, 0x00, 0x01}) {
		t.Fatalf("frame1 parsed = unit %d pdu % X err %v", unit, pdu, err)
	}
	frame2, err := ReadASCIIFrame(r)
	if err != nil {
		t.Fatalf("ReadASCIIFrame #2 error: %v", err)
	}
	unit, pdu, err = ParseASCIIFrame(frame2)
	if err != nil || unit != 0x02 || !bytes.Equal(pdu, []byte{0x03, 0x00, 0x01, 0x00, 0x02}) {
		t.Fatalf("frame2 parsed = unit %d pdu % X err %v", unit, pdu, err)
	}
	if _, err := ReadASCIIFrame(r); !errors.Is(err, io.EOF) {
		t.Fatalf("ReadASCIIFrame at EOF err = %v, want io.EOF", err)
	}
}

// TestReadRTUFrame 验证从流中读取帧：以完整帧输入能读出正确内容。
func TestReadRTUFrame(t *testing.T) {
	frame := BuildRTUFrame(0x01, []byte{0x03, 0x00, 0x00, 0x00, 0x02})
	r := bytes.NewReader(frame)
	got, err := ReadRTUFrame(r, 10*time.Millisecond, 256)
	if err != nil {
		t.Fatalf("ReadRTUFrame error: %v", err)
	}
	if !bytes.Equal(got, frame) {
		t.Fatalf("got % X, want % X", got, frame)
	}
}

// TestReadRTUFrameEOF 验证空流返回 EOF。
func TestReadRTUFrameEOF(t *testing.T) {
	if _, err := ReadRTUFrame(bytes.NewReader(nil), 5*time.Millisecond, 256); !errors.Is(err, io.EOF) {
		t.Fatalf("ReadRTUFrame empty err = %v, want io.EOF", err)
	}
}

// TestMBAPFrameFromReader 验证按 MBAP 长度头从流中读取完整帧（含粘包/拆包场景）。
func TestMBAPFrameFromReader(t *testing.T) {
	f1 := BuildMBAPFrame(1, 1, []byte{0x03, 0x00, 0x00, 0x00, 0x01})
	f2 := BuildMBAPFrame(2, 2, []byte{0x03, 0x00, 0x01, 0x00, 0x01})
	r := bytes.NewReader(append(append([]byte{}, f1...), f2...))
	got1, err := ReadMBAPFrame(r)
	if err != nil || !bytes.Equal(got1, f1) {
		t.Fatalf("frame1 err=%v got=% X", err, got1)
	}
	got2, err := ReadMBAPFrame(r)
	if err != nil || !bytes.Equal(got2, f2) {
		t.Fatalf("frame2 err=%v got=% X", err, got2)
	}
	if _, err := ReadMBAPFrame(r); !errors.Is(err, io.EOF) {
		t.Fatalf("ReadMBAPFrame EOF err = %v, want io.EOF", err)
	}
}
