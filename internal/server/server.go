package server

import (
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/suapapa/ko-epggrab/internal/config"
	"github.com/suapapa/ko-epggrab/internal/epg"
	"github.com/suapapa/ko-epggrab/internal/scheduler"
)

// Server exposes the REST API, /xmltv.xml, and embedded web UI.
type Server struct {
	cm    *config.Manager
	sched *scheduler.Scheduler
	logs  *scheduler.LogBuffer
	webFS fs.FS
}

func New(cm *config.Manager, sched *scheduler.Scheduler, logs *scheduler.LogBuffer, webFS fs.FS) *Server {
	return &Server{cm: cm, sched: sched, logs: logs, webFS: webFS}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/channels", s.handleChannels)
	mux.HandleFunc("/api/config", s.handleConfig)
	mux.HandleFunc("/api/config.yaml", s.handleConfigYAML)
	mux.HandleFunc("/api/actions/fetch-channels", s.handleFetchChannels)
	mux.HandleFunc("/api/actions/generate-xmltv", s.handleGenerateXMLTV)
	mux.HandleFunc("/api/logs", s.handleLogs)
	mux.HandleFunc("/xmltv.xml", s.handleXMLTV)

	if s.webFS != nil {
		mux.Handle("/", http.FileServer(http.FS(s.webFS)))
	}

	return mux
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	paths := s.cm.Paths()
	cfg := s.cm.Get()
	state, lastFetch, lastGenerate, _, lastSock := s.sched.Snapshot()
	nextFetch, nextGen := s.sched.NextTimes()
	selectedTotal, selectedBy := cfg.CountSelected()

	chExists := false
	var providers, total int
	var updated string
	if st, err := os.Stat(paths.ChannelsCachePath); err == nil && st.Size() > 0 {
		chExists = true
		if db, err := epg.LoadChannelDB(paths.ChannelsCachePath); err == nil {
			providers, total, updated = db.Summary()
		}
	}

	xmlExists, xmlSize, xmlMtime := fileInfo(paths.XMLTVPath)
	sockExists := false
	if st, err := os.Stat(paths.XMLTVSockPath); err == nil {
		sockExists = !st.IsDir()
	}

	writeJSON(w, map[string]any{
		"state":                state,
		"last_channel_fetch":   lastFetch,
		"last_xmltv_generate":  lastGenerate,
		"next_channel_fetch":   formatTimePtr(nextFetch),
		"next_xmltv_generate":  formatTimePtr(nextGen),
		"selected_count":       selectedTotal,
		"selected_by_provider": selectedBy,
		"channels_db": map[string]any{
			"exists":         chExists,
			"providers":      providers,
			"total_channels": total,
			"updated":        updated,
		},
		"xmltv": map[string]any{
			"exists": xmlExists,
			"size":   xmlSize,
			"mtime":  formatTimePtr(xmlMtime),
			"url":    "/xmltv.xml",
		},
		"socket": map[string]any{
			"enabled":   cfg.Output.SendToSocket,
			"path":      paths.XMLTVSockPath,
			"exists":    sockExists,
			"last_send": lastSock,
		},
		"paths": map[string]string{
			"config_path":         paths.ConfigPath,
			"channels_cache_path": paths.ChannelsCachePath,
			"xmltv_path":          paths.XMLTVPath,
			"xmltv_sock_path":     paths.XMLTVSockPath,
		},
	})
}

func (s *Server) handleChannels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := s.cm.Paths().ChannelsCachePath
	st, err := os.Stat(path)
	if err != nil || st.Size() == 0 {
		writeJSON(w, map[string]any{
			"exists":    false,
			"providers": map[string]any{},
			"updated":   "",
			"total":     0,
		})
		return
	}
	db, err := epg.LoadChannelDB(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	providers, total, updated := db.Summary()
	writeJSON(w, map[string]any{
		"exists":         true,
		"providers":      db,
		"updated":        updated,
		"total":          total,
		"provider_count": providers,
	})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, s.cm.Get())
	case http.MethodPut:
		var cfg config.Config
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.cm.Update(cfg); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		saved := s.cm.Get()
		if err := s.sched.Reload(saved); err != nil {
			http.Error(w, "config saved but cron reload failed: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if r.URL.Query().Get("trigger") == "generate" {
			go func() {
				if err := s.sched.GenerateXMLTV(); err != nil {
					log.Printf("trigger generate after config save: %v", err)
				}
			}()
		}
		writeJSON(w, saved)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleConfigYAML(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data, err := s.cm.MarshalYAML()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="config.yaml"`)
	_, _ = w.Write(data)
}

func (s *Server) handleFetchChannels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.sched.State() != scheduler.StateIdle {
		http.Error(w, "another job is already running", http.StatusConflict)
		return
	}
	go func() {
		if err := s.sched.FetchChannels(); err != nil {
			log.Printf("fetch channels: %v", err)
		}
	}()
	writeJSON(w, map[string]any{"ok": true, "state": scheduler.StateFetchingChannels})
}

func (s *Server) handleGenerateXMLTV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.sched.State() != scheduler.StateIdle {
		http.Error(w, "another job is already running", http.StatusConflict)
		return
	}
	cfg := s.cm.Get()
	total, _ := cfg.CountSelected()
	if total == 0 {
		http.Error(w, "no channels selected", http.StatusBadRequest)
		return
	}
	go func() {
		if err := s.sched.GenerateXMLTV(); err != nil {
			log.Printf("generate xmltv: %v", err)
		}
	}()
	writeJSON(w, map[string]any{"ok": true, "state": scheduler.StateGeneratingXMLTV})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	_, _, _, lastJob, _ := s.sched.Snapshot()
	writeJSON(w, map[string]any{
		"lines":    s.logs.Lines(),
		"last_job": lastJob,
	})
}

func (s *Server) handleXMLTV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := s.cm.Paths().XMLTVPath
	if _, err := os.Stat(path); err != nil {
		http.Error(w, "xmltv.xml not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	http.ServeFile(w, r, path)
}

func fileInfo(path string) (exists bool, size int64, mtime time.Time) {
	st, err := os.Stat(path)
	if err != nil {
		return false, 0, time.Time{}
	}
	return true, st.Size(), st.ModTime()
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func formatTimePtr(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.Format(time.RFC3339)
}
