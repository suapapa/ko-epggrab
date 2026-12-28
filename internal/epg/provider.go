package epg

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// LogFunc writes a formatted log line (used to stream progress into the UI log buffer).
type LogFunc func(format string, args ...any)

// ProviderSpec holds metadata and HTTP settings for an EPG provider.
type ProviderSpec struct {
	Name         string
	Referer      string
	TPS          float64
	ExtraHeaders map[string]string
}

// Provider fetches service channels and broadcast schedules from a Korean EPG source.
type Provider interface {
	Spec() ProviderSpec
	FetchChannels(ctx context.Context, client *HTTPClient, logf LogFunc) ([]*ChannelInfo, error)
	FetchPrograms(ctx context.Context, client *HTTPClient, channels []*Channel, fetchDays int, logf LogFunc) error
}

// ChannelSelectionItem represents a user-selected channel entry to resolve against the ChannelDB.
type ChannelSelectionItem struct {
	ServiceID string
	Name      string
	No        string
	Category  string
	IconURL   string
	ID        string
}

// FetchRequest configures a full EPG fetch run across selected channels.
type FetchRequest struct {
	FetchDays      int
	Parallel       bool
	HTTPProxy      string
	IDTemplate     string
	AddChannelIcon bool
	Selected       map[string][]ChannelSelectionItem
}

// Engine orchestrates channel discovery and program fetching across registered providers.
type Engine struct {
	providers map[string]Provider
}

// NewEngine creates an Engine with the given providers.
func NewEngine(providers ...Provider) *Engine {
	m := make(map[string]Provider, len(providers))
	for _, p := range providers {
		name := strings.ToUpper(p.Spec().Name)
		m[name] = p
	}
	return &Engine{providers: m}
}

// ProviderNames returns registered provider names in canonical ProviderOrder.
func (e *Engine) ProviderNames() []string {
	var names []string
	seen := make(map[string]bool, len(e.providers))
	for _, name := range ProviderOrder {
		if _, ok := e.providers[name]; ok {
			names = append(names, name)
			seen[name] = true
		}
	}
	var extras []string
	for name := range e.providers {
		if !seen[name] {
			extras = append(extras, name)
		}
	}
	sort.Strings(extras)
	return append(names, extras...)
}

func prefixLog(providerName string, base LogFunc) LogFunc {
	if base == nil {
		return func(string, ...any) {}
	}
	prefix := fmt.Sprintf("[%-5s] ", providerName)
	return func(format string, args ...any) {
		base(prefix+format, args...)
	}
}

func (e *Engine) newClient(p Provider, httpProxy string, logf LogFunc) (*HTTPClient, error) {
	spec := p.Spec()
	tps := spec.TPS
	if tps <= 0 {
		tps = 1.0
	}
	return NewHTTPClient(ClientOptions{
		Referer:      spec.Referer,
		TPS:          tps,
		HTTPProxy:    httpProxy,
		ExtraHeaders: spec.ExtraHeaders,
		Logf:         logf,
	})
}

// UpdateChannels fetches channel lists from all registered providers and updates cachePath.
// Partial failures preserve previously cached entries for failed providers while saving succeeded ones.
func (e *Engine) UpdateChannels(ctx context.Context, cachePath, httpProxy string, parallel bool, logf LogFunc) (ChannelDB, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}

	db, err := LoadChannelDB(cachePath)
	if err != nil {
		db = make(ChannelDB)
	}

	names := e.ProviderNames()
	type result struct {
		name     string
		channels []*ChannelInfo
		err      error
	}

	results := make([]result, len(names))
	runOne := func(idx int, name string) {
		p := e.providers[name]
		plog := prefixLog(name, logf)
		client, err := e.newClient(p, httpProxy, plog)
		if err != nil {
			results[idx] = result{name: name, err: err}
			return
		}
		plog("채널 목록 수집 중...")
		chs, err := p.FetchChannels(ctx, client, plog)
		if err != nil {
			plog("[ERROR] 채널 목록 수집 실패: %v", err)
			results[idx] = result{name: name, err: err}
			return
		}
		plog("%d개 채널 수집 완료", len(chs))
		results[idx] = result{name: name, channels: chs}
	}

	if parallel {
		var wg sync.WaitGroup
		for i, name := range names {
			wg.Add(1)
			go func(idx int, prov string) {
				defer wg.Done()
				runOne(idx, prov)
			}(i, name)
		}
		wg.Wait()
	} else {
		for i, name := range names {
			if ctx.Err() != nil {
				break
			}
			runOne(i, name)
		}
	}

	nowStr := NowKST().Format(time.RFC3339)
	var failed []string
	succeeded := 0
	for _, r := range results {
		if r.err != nil {
			failed = append(failed, fmt.Sprintf("%s(%v)", r.name, r.err))
			continue
		}
		if r.name == "" {
			continue
		}
		succeeded++
		db[r.name] = &ProviderChannels{
			Updated:  nowStr,
			Total:    len(r.channels),
			Channels: r.channels,
		}
	}

	if succeeded > 0 {
		if err := SaveChannelDB(cachePath, db); err != nil {
			return db, fmt.Errorf("save channel cache: %w", err)
		}
		logf("채널 캐시 저장 완료: %s (성공 %d / 실패 %d)", cachePath, succeeded, len(failed))
	}

	if len(failed) > 0 {
		return db, fmt.Errorf("일부 프로바이더 채널 수집 실패 (%d/%d): %s", len(failed), len(names), strings.Join(failed, ", "))
	}
	return db, nil
}

// ResolveChannels merges user-selected channels with fresh ChannelDB metadata and renders unique XMLTV channel IDs.
func (e *Engine) ResolveChannels(req FetchRequest, db ChannelDB, logf LogFunc) (map[string][]*Channel, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	byProvider := make(map[string][]*Channel)
	seenIDs := make(map[string]int)

	for _, provName := range e.ProviderNames() {
		items := req.Selected[provName]
		if len(items) == 0 {
			continue
		}
		plog := prefixLog(provName, logf)

		dbIndex := make(map[string]*ChannelInfo)
		if pc, ok := db[provName]; ok && pc != nil {
			for _, ch := range pc.Channels {
				if ch != nil {
					dbIndex[ch.ServiceID] = ch
				}
			}
		}

		var resolved []*Channel
		unavailable := 0
		for idx, sel := range items {
			svcID := NormText(sel.ServiceID)
			if svcID == "" {
				unavailable++
				continue
			}

			ch := &Channel{
				Provider:  provName,
				ServiceID: svcID,
			}

			if fresh, ok := dbIndex[svcID]; ok {
				ch.Name = fresh.Name
				ch.No = fresh.No
				ch.Category = fresh.Category
				ch.IconURL = fresh.IconURL
			} else if NormText(sel.Name) == "" {
				plog("WARN 채널 DB에서 찾을 수 없는 ServiceId 건너뜀: %s", svcID)
				unavailable++
				continue
			}

			// Apply user overrides when provided.
			if v := NormText(sel.Name); v != "" {
				ch.Name = v
			}
			if v := NormText(sel.No); v != "" {
				ch.No = v
			}
			if v := NormText(sel.Category); v != "" {
				ch.Category = v
			}
			if v := NormText(sel.IconURL); v != "" {
				ch.IconURL = v
			}
			if ch.No == "" {
				ch.No = fmt.Sprintf("%d", idx)
			}

			if v := NormText(sel.ID); v != "" {
				ch.ID = v
			} else {
				rendered, err := RenderIDTemplate(req.IDTemplate, IDTemplateData{
					ServiceID: ch.ServiceID,
					Provider:  ch.Provider,
					Name:      ch.Name,
					No:        ch.No,
					Category:  ch.Category,
				})
				if err != nil {
					plog("WARN id_template 렌더링 실패 (%v), 기본값 사용", err)
					rendered = fmt.Sprintf("%s.%s", ch.ServiceID, strings.ToLower(ch.Provider))
				}
				ch.ID = rendered
			}

			if !req.AddChannelIcon {
				ch.IconURL = ""
			}

			ch.Sanitize()
			seenIDs[ch.ID]++
			resolved = append(resolved, ch)
		}

		plog("요청 %d - 미매칭 %d = 최종 %d개 채널", len(items), unavailable, len(resolved))
		if len(resolved) > 0 {
			byProvider[provName] = resolved
		}
	}

	var dups []string
	for id, cnt := range seenIDs {
		if cnt > 1 {
			dups = append(dups, fmt.Sprintf("%s(%d)", id, cnt))
		}
	}
	if len(dups) > 0 {
		sort.Strings(dups)
		return nil, fmt.Errorf("중복된 XMLTV 채널 ID가 발견되었습니다: %s", strings.Join(dups, ", "))
	}

	return byProvider, nil
}

// FetchPrograms fetches programs for all selected channels across providers and returns ordered channels.
func (e *Engine) FetchPrograms(ctx context.Context, req FetchRequest, db ChannelDB, logf LogFunc) ([]*Channel, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	fetchDays := req.FetchDays
	if fetchDays <= 0 {
		fetchDays = 2
	}

	byProvider, err := e.ResolveChannels(req, db, logf)
	if err != nil {
		return nil, err
	}
	if len(byProvider) == 0 {
		return nil, fmt.Errorf("선택된 유효 채널이 없습니다")
	}

	var activeProviders []string
	for _, name := range e.ProviderNames() {
		if len(byProvider[name]) > 0 {
			activeProviders = append(activeProviders, name)
		}
	}

	var mu sync.Mutex
	var failed []string

	runProvider := func(name string) {
		p := e.providers[name]
		chs := byProvider[name]
		plog := prefixLog(name, logf)
		client, err := e.newClient(p, req.HTTPProxy, plog)
		if err != nil {
			plog("[ERROR] HTTP 클라이언트 생성 실패: %v", err)
			mu.Lock()
			failed = append(failed, name)
			mu.Unlock()
			return
		}
		if err := p.FetchPrograms(ctx, client, chs, fetchDays, plog); err != nil {
			plog("[ERROR] 편성표 수집 실패: %v", err)
			mu.Lock()
			failed = append(failed, name)
			mu.Unlock()
			return
		}
		totalProgs := 0
		for _, ch := range chs {
			totalProgs += len(ch.Programs)
		}
		plog("편성표 수집 완료 (%d개 채널, %d개 프로그램)", len(chs), totalProgs)
	}

	if req.Parallel && len(activeProviders) > 1 {
		var wg sync.WaitGroup
		for _, name := range activeProviders {
			wg.Add(1)
			go func(prov string) {
				defer wg.Done()
				runProvider(prov)
			}(name)
		}
		wg.Wait()
	} else {
		for _, name := range activeProviders {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			runProvider(name)
		}
	}

	var all []*Channel
	totalPrograms := 0
	for _, name := range activeProviders {
		for _, ch := range byProvider[name] {
			all = append(all, ch)
			totalPrograms += len(ch.Programs)
		}
	}

	if totalPrograms == 0 && len(failed) > 0 {
		return all, fmt.Errorf("모든 프로바이더에서 편성표를 가져오지 못했습니다: %s", strings.Join(failed, ", "))
	}
	if len(failed) > 0 {
		logf("WARN 일부 프로바이더 수집 실패: %s", strings.Join(failed, ", "))
	}
	return all, nil
}
