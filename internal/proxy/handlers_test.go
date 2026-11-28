package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"conslee/internal/config"
)

func newTestConslee() *Conslee {
	return &Conslee{
		rt:  &fakeRuntime{running: map[string]bool{}},
		reg: NewRegistry(),
		cfg: &config.Config{Server: config.ServerConfig{ListenAddr: ":8800"}},
	}
}

func postJSON(t *testing.T, h http.HandlerFunc, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func createService(t *testing.T, c *Conslee, body string) *httptest.ResponseRecorder {
	t.Helper()
	return postJSON(t, c.HandleCreateService, "/api/services", body)
}

func TestCreateServicePersistsSkipProxyCheck(t *testing.T) {
	c := newTestConslee()

	rec := createService(t, c, `{
		"name":"app","host":"app.example.com","containers":["app-1"],
		"targetUrl":"http://127.0.0.1:9000","mode":"on_demand",
		"idleTimeout":"5m","startupTimeout":"30s","skipProxyCheck":true
	}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	svc, ok := c.reg.GetByName("app")
	if !ok {
		t.Fatal("service was not registered")
	}
	if !svc.Config.SkipProxyCheck {
		t.Error("skipProxyCheck was not stored")
	}

	list := httptest.NewRecorder()
	c.HandleListServices(list, httptest.NewRequest(http.MethodGet, "/api/services", nil))
	var dtos []ServiceStatusDTO
	if err := json.Unmarshal(list.Body.Bytes(), &dtos); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(dtos) != 1 || !dtos[0].SkipProxyCheck {
		t.Errorf("list DTO does not expose skipProxyCheck: %+v", dtos)
	}
}

func TestUpdateServiceTogglesSkipProxyCheck(t *testing.T) {
	c := newTestConslee()
	if rec := createService(t, c, `{
		"name":"app","host":"app.example.com","containers":["app-1"],
		"targetUrl":"http://127.0.0.1:9000","mode":"on_demand",
		"idleTimeout":"5m","startupTimeout":"30s"
	}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec := postJSON(t, c.HandleUpdateService, "/api/services/app/settings", `{"skipProxyCheck":true}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	svc, _ := c.reg.GetByName("app")
	if !svc.Config.SkipProxyCheck {
		t.Error("skipProxyCheck was not enabled")
	}

	rec = postJSON(t, c.HandleUpdateService, "/api/services/app/settings", `{"skipProxyCheck":false}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d", rec.Code)
	}
	if svc.Config.SkipProxyCheck {
		t.Error("skipProxyCheck was not disabled")
	}
}

func TestUpdateServiceRejectsEmptyTargetForOnDemand(t *testing.T) {
	c := newTestConslee()
	if rec := createService(t, c, `{
		"name":"app","host":"app.example.com","containers":["app-1"],
		"targetUrl":"http://127.0.0.1:9000","mode":"on_demand",
		"idleTimeout":"5m","startupTimeout":"30s"
	}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec := postJSON(t, c.HandleUpdateService, "/api/services/app/settings", `{"targetUrl":""}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}

	svc, _ := c.reg.GetByName("app")
	if svc.Config.TargetURL != "http://127.0.0.1:9000" || svc.Target == nil {
		t.Error("target must stay untouched after a rejected update")
	}
}

func TestUpdateServiceClearsTargetForScheduleOnly(t *testing.T) {
	c := newTestConslee()
	if rec := createService(t, c, `{
		"name":"batch","containers":["batch-1"],"mode":"schedule_only",
		"idleTimeout":"0s","startupTimeout":"30s",
		"schedule":{"days":[],"start":"09:00","stop":"18:00"}
	}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec := postJSON(t, c.HandleUpdateService, "/api/services/batch/settings", `{"targetUrl":""}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	svc, _ := c.reg.GetByName("batch")
	if svc.Config.TargetURL != "" || svc.Target != nil {
		t.Error("targetUrl should be cleared for schedule_only services")
	}
}

func TestCreateServiceRejectsDuplicateHostAndContainer(t *testing.T) {
	c := newTestConslee()
	body := `{
		"name":"app","host":"app.example.com","containers":["app-1"],
		"targetUrl":"http://127.0.0.1:9000","mode":"on_demand",
		"idleTimeout":"5m","startupTimeout":"30s"
	}`
	if rec := createService(t, c, body); rec.Code != http.StatusCreated {
		t.Fatalf("first create status = %d", rec.Code)
	}

	dupHost := `{
		"name":"other","host":"app.example.com","containers":["other-1"],
		"targetUrl":"http://127.0.0.1:9001","mode":"on_demand",
		"idleTimeout":"5m","startupTimeout":"30s"
	}`
	if rec := createService(t, c, dupHost); rec.Code != http.StatusConflict {
		t.Errorf("duplicate host status = %d, want 409", rec.Code)
	}

	dupContainer := `{
		"name":"other2","host":"other.example.com","containers":["app-1"],
		"targetUrl":"http://127.0.0.1:9002","mode":"on_demand",
		"idleTimeout":"5m","startupTimeout":"30s"
	}`
	if rec := createService(t, c, dupContainer); rec.Code != http.StatusConflict {
		t.Errorf("duplicate container status = %d, want 409", rec.Code)
	}
}

func TestSystemStatusExposesClock(t *testing.T) {
	c := newTestConslee()
	rec := httptest.NewRecorder()
	c.HandleGetSystem(rec, httptest.NewRequest(http.MethodGet, "/api/system", nil))

	var dto SystemStatusDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if dto.TimeZone == "" {
		t.Error("timeZone is empty")
	}
	now, err := time.Parse(time.RFC3339, dto.Now)
	if err != nil {
		t.Fatalf("now is not RFC3339: %q", dto.Now)
	}
	if delta := time.Since(now); delta < -time.Minute || delta > time.Minute {
		t.Errorf("server clock is off by %v", delta)
	}
}
