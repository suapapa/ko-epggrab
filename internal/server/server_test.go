package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suapapa/ko-epggrab/internal/config"
	"github.com/suapapa/ko-epggrab/internal/epg"
	"github.com/suapapa/ko-epggrab/internal/scheduler"
)

type stubProvider struct{}

func (s *stubProvider) Spec() epg.ProviderSpec {
	return epg.ProviderSpec{Name: "NAVER", TPS: 100}
}

func (s *stubProvider) FetchChannels(_ context.Context, _ *epg.HTTPClient, _ epg.LogFunc) ([]*epg.ChannelInfo, error) {
	return []*epg.ChannelInfo{
		{Name: "KBS1", No: "9", ServiceID: "814574", Category: "지상파"},
	}, nil
}

func (s *stubProvider) FetchPrograms(_ context.Context, _ *epg.HTTPClient, channels []*epg.Channel, _ int, _ epg.LogFunc) error {
	day := epg.DateKST(2026, 12, 28)
	for _, ch := range channels {
		ch.Programs = append(ch.Programs, &epg.Program{
			ChannelID: ch.ID,
			StartTime: day.Add(21 * time.Hour),
			EndTime:   day.Add(22 * time.Hour),
			Title:     "KBS 뉴스9",
		})
	}
	return nil
}

func TestServerEndToEndFlow(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		HTTPAddr:          ":0",
		ConfigPath:        filepath.Join(dir, "config.yaml"),
		ChannelsCachePath: filepath.Join(dir, "channels.json"),
		XMLTVPath:         filepath.Join(dir, "xmltv.xml"),
		XMLTVSockPath:     filepath.Join(dir, "xmltv.sock"),
	}
	cm, err := config.NewManager(paths)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	logs := scheduler.NewLogBuffer(100)
	engine := epg.NewEngine(&stubProvider{})
	sched := scheduler.New(cm, engine, logs)
	if err := sched.Start(); err != nil {
		t.Fatalf("sched.Start: %v", err)
	}
	defer sched.Stop()

	srv := New(cm, sched, logs, nil)
	h := srv.Handler()

	// 1. Fetch channels synchronously via scheduler, then query /api/channels.
	if err := sched.FetchChannels(); err != nil {
		t.Fatalf("FetchChannels: %v", err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/channels", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"814574"`) {
		t.Fatalf("/api/channels unexpected: %d %s", rec.Code, rec.Body.String())
	}

	// 2. PUT /api/config selecting KBS1.
	cfg := cm.Get()
	cfg.Output.SendToSocket = false
	cfg.Channels["NAVER"] = []config.SelectedChannel{{ServiceID: "814574", Name: "KBS1"}}
	body, _ := json.Marshal(cfg)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/config failed: %d %s", rec.Code, rec.Body.String())
	}

	// 3. GET /api/config.yaml returns YAML.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/config.yaml", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `service_id: "814574"`) {
		t.Fatalf("GET /api/config.yaml unexpected: %d %s", rec.Code, rec.Body.String())
	}

	// 4. Generate XMLTV and fetch /xmltv.xml.
	if err := sched.GenerateXMLTV(); err != nil {
		t.Fatalf("GenerateXMLTV: %v", err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/xmltv.xml", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "KBS 뉴스9") {
		t.Fatalf("GET /xmltv.xml unexpected: %d %s", rec.Code, rec.Body.String())
	}

	// 5. GET /api/status reports paths and xmltv.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"config_path"`) {
		t.Fatalf("GET /api/status unexpected: %d %s", rec.Code, rec.Body.String())
	}
}
