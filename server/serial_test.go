package main

import "testing"

// TestValidateSerialConfig 验证串口参数合法性校验（设备路径、波特率、数据位、校验、停止位）。
func TestValidateSerialConfig(t *testing.T) {
	valid := SerialConfig{Device: "/dev/ttyUSB0", Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1}
	if err := ValidateSerialConfig(valid); err != nil {
		t.Errorf("valid config err: %v", err)
	}
	cases := []struct {
		name string
		cfg  SerialConfig
	}{
		{"empty device", SerialConfig{Device: "", Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1}},
		{"bad baud", SerialConfig{Device: "/dev/ttyUSB0", Baud: 12345, DataBits: 8, Parity: "N", StopBits: 1}},
		{"bad databits", SerialConfig{Device: "/dev/ttyUSB0", Baud: 9600, DataBits: 7, Parity: "N", StopBits: 1}},
		{"bad parity", SerialConfig{Device: "/dev/ttyUSB0", Baud: 9600, DataBits: 8, Parity: "X", StopBits: 1}},
		{"bad stopbits", SerialConfig{Device: "/dev/ttyUSB0", Baud: 9600, DataBits: 8, Parity: "N", StopBits: 3}},
	}
	for _, tc := range cases {
		if err := ValidateSerialConfig(tc.cfg); err == nil {
			t.Errorf("%s: ValidateSerialConfig err = nil, want error", tc.name)
		}
	}
}

// TestOpenSerialMissingDevice 验证打开不存在的串口设备返回明确错误。
func TestOpenSerialMissingDevice(t *testing.T) {
	cfg := SerialConfig{Device: "/dev/tty-not-exist-modbus", Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1}
	port, err := OpenSerial(cfg)
	if err == nil {
		_ = port.Close()
		t.Fatal("OpenSerial(missing) err = nil, want error")
	}
}

// TestOpenSerialBadParams 验证非法参数在打开设备之前被拒绝。
func TestOpenSerialBadParams(t *testing.T) {
	if _, err := OpenSerial(SerialConfig{Device: "/dev/ttyUSB0", Baud: 12345, DataBits: 8, Parity: "N", StopBits: 1}); err == nil {
		t.Fatal("OpenSerial(bad baud) err = nil, want error")
	}
}

// TestSerialSpeedTable 验证波特率到 termios 值的映射覆盖常见规格。
func TestSerialSpeedTable(t *testing.T) {
	for _, baud := range []int{1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200} {
		if _, err := serialSpeed(baud); err != nil {
			t.Errorf("serialSpeed(%d) error: %v", baud, err)
		}
	}
	if _, err := serialSpeed(300); err == nil {
		t.Error("serialSpeed(300) err = nil, want error")
	}
}
