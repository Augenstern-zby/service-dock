package main

import (
	"encoding/json"
	"net/http/httptest"
	"runtime"
	"testing"
)

func TestHostEndpoint(t *testing.T) {
	handler := (&manager{}).handler("9764", "")
	request := httptest.NewRequest("GET", "/api/host", nil)
	response := httptest.NewRecorder()
	handler(response, request)
	if response.Code != 403 {
		t.Fatalf("nonlocal host returned HTTP %d", response.Code)
	}
	request.Host = "localhost:9764"
	response = httptest.NewRecorder()
	handler(response, request)
	var stats hostStats
	if err := json.Unmarshal(response.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if response.Code != 200 || stats.Platform != runtime.GOOS || stats.CPUs < 1 || stats.CPU != nil || stats.DiskRead != nil || stats.Upload != nil {
		t.Fatalf("unexpected initial sample: HTTP %d %s", response.Code, response.Body)
	}
	if stats.Disks == nil {
		t.Fatal("host response must provide a disk array")
	}
	for _, disk := range stats.Disks {
		if disk.Path == "" || disk.Total == 0 || disk.Used != nil && *disk.Used > disk.Total {
			t.Errorf("invalid disk usage: %+v", disk)
		}
	}
}

func TestHostCounterDeltas(t *testing.T) {
	percent := cpuPercent(&hostCounters{100, 40}, &hostCounters{120, 45})
	if percent == nil || *percent != 25 {
		t.Fatalf("CPU percent = %v", percent)
	}
	if cpuPercent(&hostCounters{100, 40}, &hostCounters{100, 40}) != nil {
		t.Fatal("CPU percent requires elapsed ticks")
	}
	previous := map[string]hostCounters{"active": {100, 200}, "removed": {300, 400}, "reset": {200, 100}}
	current := map[string]hostCounters{"active": {110, 240}, "added": {500, 900}, "reset": {2, 1}}
	read, write := counterRates(previous, current, 2)
	if read == nil || write == nil || *read != 5 || *write != 20 {
		t.Fatal("rates must use elapsed time and ignore new, removed, and reset counters")
	}
}
