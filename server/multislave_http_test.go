package main

import (
	"net"
	"net/http"
	"testing"
	"time"
)

// TestAPIDatastoreMultiUnit 验证数据表 API 支持按 unit 参数读写不同从站的数据表，
// 且缺省从站与指定从站互不串数据。
func TestAPIDatastoreMultiUnit(t *testing.T) {
	_, srv := newTestApp(t)
	// 配置两个从站
	cfg := DefaultConfig()
	cfg.Slaves = []SlaveDef{
		{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
		{UnitID: 2, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
	}
	if code, body := doJSON(t, http.MethodPut, srv.URL+"/api/config", cfg); code != http.StatusOK {
		t.Fatalf("PUT config = %d %v", code, body)
	}

	// unit 1 写 holding[0]=100
	if code, body := doJSON(t, http.MethodPut, srv.URL+"/api/datastore/cell",
		map[string]any{"unit": 1, "area": "holding", "address": 0, "values": []int{100}}); code != http.StatusOK {
		t.Fatalf("PUT cell unit 1 = %d %v", code, body)
	}
	// unit 2 写 holding[0]=200
	if code, body := doJSON(t, http.MethodPut, srv.URL+"/api/datastore/cell",
		map[string]any{"unit": 2, "area": "holding", "address": 0, "values": []int{200}}); code != http.StatusOK {
		t.Fatalf("PUT cell unit 2 = %d %v", code, body)
	}
	// 读 unit 1
	code, snap1 := doJSON(t, http.MethodGet, srv.URL+"/api/datastore?unit=1", nil)
	if code != http.StatusOK {
		t.Fatalf("GET datastore unit 1 = %d", code)
	}
	if h := snap1["holding"].([]any); h[0].(float64) != 100 {
		t.Fatalf("unit 1 holding[0] = %v, want 100", h[0])
	}
	// 读 unit 2
	code, snap2 := doJSON(t, http.MethodGet, srv.URL+"/api/datastore?unit=2", nil)
	if code != http.StatusOK {
		t.Fatalf("GET datastore unit 2 = %d", code)
	}
	if h := snap2["holding"].([]any); h[0].(float64) != 200 {
		t.Fatalf("unit 2 holding[0] = %v, want 200", h[0])
	}
	// 缺省（默认从站 unit 1）
	code, snapDef := doJSON(t, http.MethodGet, srv.URL+"/api/datastore", nil)
	if code != http.StatusOK {
		t.Fatalf("GET datastore default = %d", code)
	}
	if h := snapDef["holding"].([]any); h[0].(float64) != 100 {
		t.Fatalf("default holding[0] = %v, want 100", h[0])
	}
	// 未定义 unit 返回 400
	code, errResp := doJSON(t, http.MethodGet, srv.URL+"/api/datastore?unit=99", nil)
	if code != http.StatusBadRequest || errResp["error"] == nil {
		t.Fatalf("GET undefined unit = %d %v, want 400", code, errResp)
	}
	// 清空 unit 2 不影响 unit 1
	if code, body := doJSON(t, http.MethodPost, srv.URL+"/api/datastore/clear",
		map[string]any{"unit": 2}); code != http.StatusOK {
		t.Fatalf("POST clear unit 2 = %d %v", code, body)
	}
	_, snap1b := doJSON(t, http.MethodGet, srv.URL+"/api/datastore?unit=1", nil)
	if h := snap1b["holding"].([]any); h[0].(float64) != 100 {
		t.Fatalf("unit 1 holding[0] after clearing unit 2 = %v, want 100", h[0])
	}
	_, snap2b := doJSON(t, http.MethodGet, srv.URL+"/api/datastore?unit=2", nil)
	if h := snap2b["holding"].([]any); h[0].(float64) != 0 {
		t.Fatalf("unit 2 holding[0] after clear = %v, want 0", h[0])
	}
}

// TestAPISlaveServesMultipleUnits 验证通过 API 启动从站后，同一端口可按不同 Unit ID 读到各自数据。
func TestAPISlaveServesMultipleUnits(t *testing.T) {
	_, srv := newTestApp(t)
	port := freePort(t)
	cfg := DefaultConfig()
	cfg.TCP.Port = port
	cfg.Slaves = []SlaveDef{
		{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
		{UnitID: 3, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
	}
	if code, body := doJSON(t, http.MethodPut, srv.URL+"/api/config", cfg); code != http.StatusOK {
		t.Fatalf("PUT config = %d %v", code, body)
	}
	// 写 unit 3 的 holding[1]=0x3333
	if code, body := doJSON(t, http.MethodPut, srv.URL+"/api/datastore/cell",
		map[string]any{"unit": 3, "area": "holding", "address": 1, "values": []int{0x3333}}); code != http.StatusOK {
		t.Fatalf("PUT unit 3 = %d %v", code, body)
	}
	if code, body := doJSON(t, http.MethodPost, srv.URL+"/api/slave/start", nil); code != http.StatusOK {
		t.Fatalf("slave start = %d %v", code, body)
	}
	defer doJSON(t, http.MethodPost, srv.URL+"/api/slave/stop", nil)

	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+itoa(port), time.Second)
	if err != nil {
		t.Fatalf("dial slave: %v", err)
	}
	defer conn.Close()
	// 用 unit 3 读 holding[1]
	if _, err := conn.Write(BuildMBAPFrame(1, 3, BuildReadRequestPDU(FuncReadHoldingRegs, 1, 1))); err != nil {
		t.Fatal(err)
	}
	frame, err := ReadMBAPFrame(conn)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	resp, err := ParseResponsePDU(frame[mbapHeaderLen:])
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Registers) != 1 || resp.Registers[0] != 0x3333 {
		t.Fatalf("unit 3 registers = %v, want [0x3333]", resp.Registers)
	}
	// 状态包含各从站计数
	code, st := doJSON(t, http.MethodGet, srv.URL+"/api/slave/status", nil)
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	units, ok := st["units"].([]any)
	if !ok || len(units) != 2 {
		t.Fatalf("status units = %v, want 2 units", st["units"])
	}

}
