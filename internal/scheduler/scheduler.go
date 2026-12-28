package scheduler

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/suapapa/ko-epggrab/internal/config"
	"github.com/suapapa/ko-epggrab/internal/epg"
	"github.com/suapapa/ko-epggrab/internal/socket"
	"github.com/suapapa/ko-epggrab/internal/xmltv"
)

type JobState string

const (
	StateIdle             JobState = "idle"
	StateFetchingChannels JobState = "fetching_channels"
	StateGeneratingXMLTV  JobState = "generating_xmltv"
)

type JobType string

const (
	JobFetchChannels JobType = "fetch_channels"
	JobGenerateXMLTV JobType = "generate_xmltv"
)

type JobResult struct {
	Type       JobType   `json:"type"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	DurationMs int64     `json:"duration_ms"`
	Success    bool      `json:"success"`
	Error      string    `json:"error,omitempty"`
}

type SocketSendResult struct {
	At      time.Time `json:"at"`
	Success bool      `json:"success"`
	Error   string    `json:"error,omitempty"`
}

// Scheduler manages cron schedules, serialized job execution, and status snapshots.
type Scheduler struct {
	mu sync.Mutex

	cm     *config.Manager
	engine *epg.Engine
	logs   *LogBuffer

	ctx    context.Context
	cancel context.CancelFunc

	cron            *cron.Cron
	fetchEntryID    cron.EntryID
	generateEntryID cron.EntryID

	state          JobState
	lastFetch      *JobResult
	lastGenerate   *JobResult
	lastSocketSend *SocketSendResult
	lastJob        *JobResult
	busy           bool
}

func New(cm *config.Manager, engine *epg.Engine, logs *LogBuffer) *Scheduler {
	ctx, cancel := context.WithCancel(context.Background())
	return &Scheduler{
		cm:     cm,
		engine: engine,
		logs:   logs,
		ctx:    ctx,
		cancel: cancel,
		cron:   cron.New(cron.WithLocation(epg.KST)),
		state:  StateIdle,
	}
}

func (s *Scheduler) Start() error {
	cfg := s.cm.Get()
	if err := s.reloadLocked(cfg); err != nil {
		return err
	}
	s.cron.Start()
	return nil
}

func (s *Scheduler) Stop() {
	s.cancel()
	ctx := s.cron.Stop()
	<-ctx.Done()
}

func (s *Scheduler) Reload(cfg config.Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadLocked(cfg)
}

func (s *Scheduler) reloadLocked(cfg config.Config) error {
	if s.fetchEntryID != 0 {
		s.cron.Remove(s.fetchEntryID)
		s.fetchEntryID = 0
	}
	if s.generateEntryID != 0 {
		s.cron.Remove(s.generateEntryID)
		s.generateEntryID = 0
	}

	id, err := s.cron.AddFunc(cfg.Schedule.ChannelFetch, func() {
		if err := s.FetchChannels(); err != nil {
			log.Printf("cron channel fetch failed: %v", err)
		}
	})
	if err != nil {
		return fmt.Errorf("schedule.channel_fetch: %w", err)
	}
	s.fetchEntryID = id

	id, err = s.cron.AddFunc(cfg.Schedule.XMLTVGenerate, func() {
		if err := s.GenerateXMLTV(); err != nil {
			log.Printf("cron generate xmltv failed: %v", err)
		}
	})
	if err != nil {
		return fmt.Errorf("schedule.xmltv_generate: %w", err)
	}
	s.generateEntryID = id
	return nil
}

func (s *Scheduler) NextTimes() (fetch, generate time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fetchEntryID != 0 {
		fetch = s.cron.Entry(s.fetchEntryID).Next
	}
	if s.generateEntryID != 0 {
		generate = s.cron.Entry(s.generateEntryID).Next
	}
	return fetch, generate
}

func (s *Scheduler) State() JobState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Scheduler) Snapshot() (state JobState, lastFetch, lastGenerate, lastJob *JobResult, lastSock *SocketSendResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, cloneJob(s.lastFetch), cloneJob(s.lastGenerate), cloneJob(s.lastJob), cloneSock(s.lastSocketSend)
}

func cloneJob(j *JobResult) *JobResult {
	if j == nil {
		return nil
	}
	cp := *j
	return &cp
}

func cloneSock(s *SocketSendResult) *SocketSendResult {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}

func (s *Scheduler) logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	log.Println(msg)
	if s.logs != nil {
		s.logs.Append(msg)
	}
}

func (s *Scheduler) FetchChannels() error {
	if !s.tryBegin(StateFetchingChannels) {
		return fmt.Errorf("another job is already running")
	}
	started := time.Now()
	s.logf("=== 채널 목록 갱신 시작 (%s) ===", started.In(epg.KST).Format(time.RFC3339))

	cfg := s.cm.Get()
	paths := s.cm.Paths()
	_, err := s.engine.UpdateChannels(s.ctx, paths.ChannelsCachePath, cfg.EPG.HTTPProxy, cfg.EPG.Parallel, s.logf)

	result := &JobResult{
		Type:       JobFetchChannels,
		StartedAt:  started,
		FinishedAt: time.Now(),
		DurationMs: time.Since(started).Milliseconds(),
		Success:    err == nil,
	}
	if err != nil {
		result.Error = err.Error()
		s.logf("[ERROR] 채널 목록 갱신 실패: %v", err)
	} else {
		s.logf("채널 목록 갱신 완료 (%.1fs)", time.Since(started).Seconds())
	}
	s.finish(result)
	return err
}

func (s *Scheduler) GenerateXMLTV() error {
	if !s.tryBegin(StateGeneratingXMLTV) {
		return fmt.Errorf("another job is already running")
	}
	started := time.Now()
	s.logf("=== XMLTV 생성 시작 (%s) ===", started.In(epg.KST).Format(time.RFC3339))

	cfg := s.cm.Get()
	paths := s.cm.Paths()
	total, _ := cfg.CountSelected()

	var err error
	if total == 0 {
		err = fmt.Errorf("선택된 채널이 없습니다")
		s.logf("[ERROR] %v", err)
	} else {
		var db epg.ChannelDB
		db, err = epg.LoadChannelDB(paths.ChannelsCachePath)
		if err != nil {
			s.logf("WARN 채널 DB 캐시를 읽을 수 없습니다 (%v); 설정의 채널 정보로 진행합니다", err)
			db = make(epg.ChannelDB)
		}

		var channels []*epg.Channel
		channels, err = s.engine.FetchPrograms(s.ctx, cfg.ToFetchRequest(), db, s.logf)
		if err != nil {
			s.logf("[ERROR] 편성표 수집 실패: %v", err)
		} else {
			opts := xmltv.Options{
				GeneratorName:  "ko-epggrab",
				AddEpisodeNum:  cfg.EPG.Title.AddEpisodeNum,
				AddRebroadcast: cfg.EPG.Title.AddRebroadcast,
				AddDescription: cfg.EPG.XMLTV.AddDescription,
				AddChannelIcon: cfg.EPG.XMLTV.AddChannelIcon,
				UseXMLTVNS:     cfg.EPG.XMLTV.UseXMLTVNS,
				Logf:           s.logf,
			}
			if err = xmltv.WriteFileAtomic(paths.XMLTVPath, channels, opts); err != nil {
				s.logf("[ERROR] XMLTV 파일 쓰기 실패: %v", err)
			} else {
				s.logf("XMLTV 파일 생성 완료: %s (%.1fs)", paths.XMLTVPath, time.Since(started).Seconds())
				if cfg.Output.SendToSocket {
					if sendErr := s.sendToSocket(); sendErr != nil {
						s.logf("[ERROR] 소켓 전송 실패: %v", sendErr)
					} else {
						s.logf("소켓 전송 완료: %s", paths.XMLTVSockPath)
					}
				}
			}
		}
	}

	result := &JobResult{
		Type:       JobGenerateXMLTV,
		StartedAt:  started,
		FinishedAt: time.Now(),
		DurationMs: time.Since(started).Milliseconds(),
		Success:    err == nil,
	}
	if err != nil {
		result.Error = err.Error()
	}
	s.finish(result)
	return err
}

func (s *Scheduler) tryBegin(state JobState) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return false
	}
	s.busy = true
	s.state = state
	return true
}

func (s *Scheduler) finish(result *JobResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy = false
	s.state = StateIdle
	s.lastJob = result
	switch result.Type {
	case JobFetchChannels:
		s.lastFetch = result
	case JobGenerateXMLTV:
		s.lastGenerate = result
	}
}

func (s *Scheduler) sendToSocket() error {
	paths := s.cm.Paths()
	err := socket.SendFile(paths.XMLTVSockPath, paths.XMLTVPath)
	res := &SocketSendResult{At: time.Now(), Success: err == nil}
	if err != nil {
		res.Error = err.Error()
	}
	s.mu.Lock()
	s.lastSocketSend = res
	s.mu.Unlock()
	return err
}
