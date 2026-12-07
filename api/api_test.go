package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/iyashjayesh/monigo/common"
	"github.com/iyashjayesh/monigo/core"
	"github.com/iyashjayesh/monigo/models"
)

func init() {
	common.SetServiceInfo("test-service", time.Now(), runtime.Version(), 1234, "7d", "5m")
	core.ConfigureServiceThresholds(&models.ServiceHealthThresholds{
		MaxCPUUsage:    95,
		MaxMemoryUsage: 95,
		MaxGoRoutines:  1000,
	})
}

func TestGetServiceInfoAPI(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/monigo/api/v1/service-info", nil)
	w := httptest.NewRecorder()
	GetServiceInfoAPI(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("expected application/json, got %q", ct)
	}

	var info models.ServiceInfo
	if err := json.NewDecoder(w.Body).Decode(&info); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if info.ServiceName != "test-service" {
		t.Errorf("expected service name 'test-service', got %q", info.ServiceName)
	}
}

func TestGetServiceInfoAPI_WrongMethod(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/monigo/api/v1/service-info", nil)
	w := httptest.NewRecorder()
	GetServiceInfoAPI(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", w.Code)
	}
}

func TestGetServiceStatistics(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/monigo/api/v1/metrics", nil)
	w := httptest.NewRecorder()
	GetServiceStatistics(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}

	var stats models.ServiceStats
	if err := json.NewDecoder(w.Body).Decode(&stats); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if stats.CoreStatistics.Goroutines <= 0 {
		t.Error("expected goroutines > 0")
	}
}

func TestGetServiceStatistics_WrongMethod(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/monigo/api/v1/metrics", nil)
	w := httptest.NewRecorder()
	GetServiceStatistics(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", w.Code)
	}
}

func TestGetGoRoutinesStats(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/monigo/api/v1/go-routines-stats", nil)
	w := httptest.NewRecorder()
	GetGoRoutinesStats(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}

	var stats models.GoRoutinesStatistic
	if err := json.NewDecoder(w.Body).Decode(&stats); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if stats.NumberOfGoroutines <= 0 {
		t.Error("expected goroutines > 0")
	}
}

func TestGetFunctionTraceDetails(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/monigo/api/v1/function", nil)
	w := httptest.NewRecorder()
	GetFunctionTraceDetails(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
}

func TestGetFunctionTraceDetails_WrongMethod(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/monigo/api/v1/function", nil)
	w := httptest.NewRecorder()
	GetFunctionTraceDetails(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", w.Code)
	}
}

func TestViewFunctionMetrics_MissingName(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/monigo/api/v1/function-details", nil)
	w := httptest.NewRecorder()
	ViewFunctionMetrics(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

func TestViewFunctionMetrics_NotFound(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/monigo/api/v1/function-details?name=nonexistent", nil)
	w := httptest.NewRecorder()
	ViewFunctionMetrics(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", w.Code)
	}
}

func TestGetServiceMetricsFromStorage_WrongMethod(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/monigo/api/v1/service-metrics", nil)
	w := httptest.NewRecorder()
	GetServiceMetricsFromStorage(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", w.Code)
	}
}

func TestGetServiceMetricsFromStorage_InvalidBody(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/monigo/api/v1/service-metrics", bytes.NewBufferString("invalid json"))
	w := httptest.NewRecorder()
	GetServiceMetricsFromStorage(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

func TestGetReportData_WrongMethod(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/monigo/api/v1/reports", nil)
	w := httptest.NewRecorder()
	GetReportData(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", w.Code)
	}
}

func TestGetReportData_UnknownTopic(t *testing.T) {
	body := `{"topic":"UnknownTopic","start_time":"2026-01-01T00:00:00Z","end_time":"2026-01-02T00:00:00Z"}`
	req := httptest.NewRequest(http.MethodPost, "/monigo/api/v1/reports", bytes.NewBufferString(body))
	w := httptest.NewRecorder()
	GetReportData(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for unknown topic, got %d", w.Code)
	}
}

func TestGetReportData_InvalidBody(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/monigo/api/v1/reports", bytes.NewBufferString("not json"))
	w := httptest.NewRecorder()
	GetReportData(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

// The dashboard charts must plot unformatted byte counts, not the display
// strings. The string fields carry a unit suffix ("6.82 MB", "15.2 GB"), so
// parsing a number out of one drops the unit and puts values of different
// magnitudes on the same axis -- which is how the Memory Distribution pie came
// to render a service using megabytes as a comparable slice to a system using
// gigabytes.
func TestServiceMetricsExposesRawMemoryBytes(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/monigo/api/v1/metrics", nil)
	w := httptest.NewRecorder()
	GetServiceStatistics(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var payload map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&payload); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	memStats, ok := payload["memory_statistics"].(map[string]interface{})
	if !ok {
		t.Fatal("response has no memory_statistics object")
	}

	// Fields the charts depend on. Absence means a chart silently falls back to
	// zero or to a formatted string.
	required := []string{
		"total_system_memory_bytes",
		"memory_used_by_system_bytes",
		"memory_used_by_service_bytes",
		"available_memory_bytes",
		"stack_memory_usage_bytes",
		"gc_pause_duration_ms",
	}
	for _, field := range required {
		v, present := memStats[field]
		if !present {
			t.Errorf("memory_statistics.%s is missing; charts cannot plot without it", field)
			continue
		}
		if _, isNumber := v.(float64); !isNumber {
			t.Errorf("memory_statistics.%s = %T, want a number (a string would carry a unit suffix)", field, v)
		}
	}

	// Total system memory is the one value that is always non-zero on a working
	// host, so it is the sanity check that these are real readings.
	if total, _ := memStats["total_system_memory_bytes"].(float64); total <= 0 {
		t.Errorf("total_system_memory_bytes = %v, want > 0", total)
	}

	// Byte counts must be plottable against each other: the service cannot use
	// more than the system total.
	svc, _ := memStats["memory_used_by_service_bytes"].(float64)
	total, _ := memStats["total_system_memory_bytes"].(float64)
	if total > 0 && svc > total {
		t.Errorf("memory_used_by_service_bytes (%v) exceeds total_system_memory_bytes (%v); "+
			"these are not in the same unit", svc, total)
	}
}

// raw_mem_stats_records is what the Heap Memory Usage chart reads. Unlike
// mem_stats_records -- whose record_value is a display number with its unit in a
// separate record_unit field -- every entry here is in one consistent unit.
func TestServiceMetricsExposesRawHeapRecords(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/monigo/api/v1/metrics", nil)
	w := httptest.NewRecorder()
	GetServiceStatistics(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var payload map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&payload); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	memStats, _ := payload["memory_statistics"].(map[string]interface{})
	records, ok := memStats["raw_mem_stats_records"].([]interface{})
	if !ok {
		t.Fatal("memory_statistics.raw_mem_stats_records is missing or not an array")
	}

	byName := map[string]float64{}
	for _, r := range records {
		rec, ok := r.(map[string]interface{})
		if !ok {
			continue
		}
		name, _ := rec["record_name"].(string)
		value, isNumber := rec["record_value"].(float64)
		if !isNumber {
			t.Errorf("raw_mem_stats_records[%q].record_value = %T, want a number", name, rec["record_value"])
			continue
		}
		byName[name] = value
	}

	// The five series the heap chart plots.
	for _, key := range []string{"heap_alloc", "heap_sys", "heap_idle", "heap_inuse", "heap_released"} {
		if _, present := byName[key]; !present {
			t.Errorf("raw_mem_stats_records is missing %q, which the heap chart plots", key)
		}
	}

	// heap_sys is everything the heap obtained from the OS, so it cannot be
	// smaller than the part currently allocated. If it is, the two are not in
	// the same unit -- exactly the bug this replaced.
	if alloc, okA := byName["heap_alloc"]; okA {
		if sys, okS := byName["heap_sys"]; okS && sys > 0 && alloc > sys {
			t.Errorf("heap_alloc (%v) exceeds heap_sys (%v); these are not in the same unit", alloc, sys)
		}
	}
}

// The dashboard chrome shows retention and storage footprint in the sidebar,
// because they are properties of the instrument rather than of any one metric.
// Both are omitted when unset rather than reported as zero, since "not
// configured" and "zero" are different states.
func TestServiceInfoExposesStorageFootprint(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/monigo/api/v1/service-info", nil)
	w := httptest.NewRecorder()
	GetServiceInfoAPI(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var info map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&info); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	// The fields the sidebar identity block reads.
	for _, field := range []string{"service_name", "process_id", "go_version"} {
		if _, ok := info[field]; !ok {
			t.Errorf("service-info is missing %q, which the sidebar identity needs", field)
		}
	}

	// storage_type is always known: it defaults to "disk".
	st, ok := info["storage_type"].(string)
	if !ok || st == "" {
		t.Errorf("storage_type = %v, want a non-empty string", info["storage_type"])
	}
	if st != "disk" && st != "memory" {
		t.Errorf("storage_type = %q, want \"disk\" or \"memory\"", st)
	}

	// The on-disk figure is only meaningful for the disk backend; reporting
	// "0 B" for the in-memory one would read as "nothing stored".
	if st == "memory" {
		if v, present := info["storage_on_disk"]; present {
			t.Errorf("storage_on_disk = %v for the memory backend; it should be omitted", v)
		}
	}
}

func TestGetFunctionFlameGraph_RejectsBadRequests(t *testing.T) {
	for _, tc := range []struct {
		name, method, url string
		want              int
	}{
		{"wrong method", http.MethodPost, "/monigo/api/v1/function-flame?name=x", http.StatusMethodNotAllowed},
		{"no name", http.MethodGet, "/monigo/api/v1/function-flame", http.StatusBadRequest},
		{"unknown profile", http.MethodGet, "/monigo/api/v1/function-flame?name=x&profile=goroutine", http.StatusBadRequest},
		{"unknown function", http.MethodGet, "/monigo/api/v1/function-flame?name=nonexistent", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			GetFunctionFlameGraph(w, httptest.NewRequest(tc.method, tc.url, nil))
			if w.Code != tc.want {
				t.Errorf("got %d, want %d (%s)", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// flameTarget is a named function so TraceFunction records it under a stable
// name rather than a closure's func1.
func flameTarget() {
	buf := make([]byte, 1<<20)
	buf[0] = 1
}

// A traced call end to end: TraceFunction writes the profiles, the endpoint
// reads them back as a tree.
func TestGetFunctionFlameGraph_TracedFunction(t *testing.T) {
	core.SetSamplingRate(1)
	t.Cleanup(func() { core.SetSamplingRate(100) })
	core.TraceFunction(context.Background(), flameTarget)

	var name string
	for n := range core.FunctionTraceDetails() {
		if strings.HasSuffix(n, ".flameTarget") {
			name = n
		}
	}
	if name == "" {
		t.Fatal("TraceFunction did not record flameTarget")
	}

	for _, tc := range []struct{ query, wantProfile string }{
		{"", "mem"}, // memory is the default
		{"&profile=mem", "mem"},
		{"&profile=cpu", "cpu"},
	} {
		t.Run("profile="+tc.wantProfile+tc.query, func(t *testing.T) {
			url := "/monigo/api/v1/function-flame?name=" + name + tc.query
			w := httptest.NewRecorder()
			GetFunctionFlameGraph(w, httptest.NewRequest(http.MethodGet, url, nil))

			if w.Code != http.StatusOK {
				t.Fatalf("got %d: %s", w.Code, w.Body.String())
			}
			if ct := w.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q", ct)
			}
			var g models.FlameGraph
			if err := json.Unmarshal(w.Body.Bytes(), &g); err != nil {
				t.Fatalf("decoding: %v", err)
			}
			if g.FunctionName != name || g.Profile != tc.wantProfile {
				t.Errorf("got %s/%s, want %s/%s", g.FunctionName, g.Profile, name, tc.wantProfile)
			}
			t.Logf("%s: sample_type=%s total=%d has_root=%v note=%q", tc.wantProfile, g.SampleType, g.Total, g.Root != nil, g.Note)
			// Either a tree or a reason there is none -- never a silent blank.
			if g.Root == nil && g.Note == "" {
				t.Error("no tree and no note")
			}
			if g.Root != nil && g.Root.Value != g.Total {
				t.Errorf("root = %d, total = %d", g.Root.Value, g.Total)
			}
			if tc.wantProfile == "mem" && g.SampleType != "inuse_space" {
				t.Errorf("memory sample type = %q, want inuse_space as the text report shows", g.SampleType)
			}
		})
	}
}
