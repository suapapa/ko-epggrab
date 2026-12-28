package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

var (
	kbsChannelListRegex = regexp.MustCompile(`(?s)window\.adminChannelList\s*=\s*JSON\.parse\('(.*?)'\)`)
	kbsDigitsRegex      = regexp.MustCompile(`\d+`)
)

const (
	kbsChannelURL     = "https://onair.kbs.co.kr"
	kbsScheduleURL    = "https://static.api.kbs.co.kr/mediafactory/v1/schedule/weekly"
	kbsMyKScheduleURL = "https://cfpwwwapi.kbs.co.kr/api/v1/myk/weekly"
	kbsMaxBatch       = 5
)

// KBS implements the KBS official schedule EPG provider.
type KBS struct{}

func (p *KBS) Spec() epg.ProviderSpec {
	return epg.ProviderSpec{
		Name:    "KBS",
		Referer: "https://onair.kbs.co.kr",
		TPS:     2.0,
	}
}

type kbsAdminChannelList struct {
	Channel []struct {
		GroupName     string `json:"channel_group_name"`
		Group         string `json:"channel_group"`
		ChannelMaster []struct {
			Title       string `json:"title"`
			ChannelCode string `json:"channel_code"`
			Logo        string `json:"image_path_channel_logo"`
		} `json:"channel_master"`
	} `json:"channel"`
}

func (p *KBS) FetchChannels(ctx context.Context, client *epg.HTTPClient, _ epg.LogFunc) ([]*epg.ChannelInfo, error) {
	text, err := client.GetText(ctx, kbsChannelURL, nil)
	if err != nil {
		return nil, err
	}
	return parseKBSChannelsHTML(text)
}

func parseKBSChannelsHTML(htmlText string) ([]*epg.ChannelInfo, error) {
	m := kbsChannelListRegex.FindStringSubmatch(htmlText)
	if m == nil {
		return nil, fmt.Errorf("window.adminChannelList not found")
	}
	rawJSON := strings.ReplaceAll(m[1], `\"`, `"`)
	rawJSON = strings.ReplaceAll(rawJSON, `\/`, `/`)
	rawJSON = strings.ReplaceAll(rawJSON, `\'`, `'`)

	var data kbsAdminChannelList
	if err := json.Unmarshal([]byte(rawJSON), &data); err != nil {
		return nil, fmt.Errorf("parse kbs channel list json: %w", err)
	}

	var out []*epg.ChannelInfo
	for _, grp := range data.Channel {
		cat := epg.NormText(grp.GroupName)
		if cat == "" {
			cat = epg.NormText(grp.Group)
		}
		for _, ch := range grp.ChannelMaster {
			out = append(out, &epg.ChannelInfo{
				Name:      epg.NormText(ch.Title),
				ServiceID: epg.NormText(ch.ChannelCode),
				Category:  cat,
				IconURL:   epg.NormText(ch.Logo),
			})
		}
	}
	return out, nil
}

type kbsScheduleBucket struct {
	LocalStationCode flexString        `json:"local_station_code"`
	ChannelCode      flexString        `json:"channel_code"`
	Schedules        []kbsScheduleItem `json:"schedules"`
}

type kbsScheduleItem struct {
	ScheduleUniqueID      flexString `json:"schedule_unique_id"`
	ProgramPlannedDate    flexString `json:"program_planned_date"`
	ProgramPlannedStart   flexString `json:"program_planned_start_time"`
	ProgramPlannedEnd     flexString `json:"program_planned_end_time"`
	ProgramTitle          string     `json:"program_title"`
	ProgrammingTableTitle string     `json:"programming_table_title"`
	ProgramSubtitle       string     `json:"program_subtitle"`
	ProgramSequenceNumber flexString `json:"program_sequence_number"`
	DeliberationGrade     string     `json:"deliberation_grade"`
	RerunClassification   string     `json:"rerun_classification"`
	ProgramActor          string     `json:"program_actor"`
	ProgramStaff          string     `json:"program_staff"`
	ProgramIntention      string     `json:"program_intention"`
	ImageW                string     `json:"image_w"`
}

func (p *KBS) FetchPrograms(ctx context.Context, client *epg.HTTPClient, channels []*epg.Channel, fetchDays int, logf epg.LogFunc) error {
	days := clampFetchDays(fetchDays, 7, "KBS", logf)
	startDay := epg.TodayKST()
	endDay := startDay.AddDate(0, 0, days-1)
	startYMD := startDay.Format("20060102")
	endYMD := endDay.Format("20060102")

	type groupKey struct {
		endpoint     string
		localStation string
	}
	type item struct {
		idx         int
		ch          *epg.Channel
		channelCode string
	}

	var groupOrder []groupKey
	groups := make(map[groupKey][]item)

	for idx, ch := range channels {
		localStation, chCode := "00", ch.ServiceID
		endpoint := kbsScheduleURL
		if strings.HasPrefix(ch.ServiceID, "cctv") || strings.HasPrefix(ch.ServiceID, "nvod") {
			endpoint = kbsMyKScheduleURL
		} else if parts := strings.SplitN(ch.ServiceID, "_", 2); len(parts) == 2 {
			localStation, chCode = parts[0], parts[1]
		}
		gk := groupKey{endpoint: endpoint, localStation: localStation}
		if _, exists := groups[gk]; !exists {
			groupOrder = append(groupOrder, gk)
		}
		groups[gk] = append(groups[gk], item{idx: idx, ch: ch, channelCode: chCode})
	}

	for _, gk := range groupOrder {
		bucket := groups[gk]
		for offset := 0; offset < len(bucket); offset += kbsMaxBatch {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			end := offset + kbsMaxBatch
			if end > len(bucket) {
				end = len(bucket)
			}
			batch := bucket[offset:end]

			codes := make([]string, len(batch))
			for i, it := range batch {
				codes[i] = it.channelCode
			}
			params := url.Values{
				"channel_code":              {strings.Join(codes, ",")},
				"program_planned_date_from": {startYMD},
				"program_planned_date_to":   {endYMD},
			}
			if gk.endpoint == kbsScheduleURL {
				params.Set("local_station_code", gk.localStation)
			}

			var buckets []kbsScheduleBucket
			if err := client.GetJSON(ctx, gk.endpoint, params, &buckets); err != nil {
				logf("WARN 요청 실패 (endpoint=%s codes=%s): %v", gk.endpoint, strings.Join(codes, ","), err)
				continue
			}

			type schKey struct{ local, code string }
			schMap := make(map[schKey][]kbsScheduleItem)
			for _, b := range buckets {
				ls := b.LocalStationCode.String()
				if ls == "" {
					ls = "00"
				}
				cc := b.ChannelCode.String()
				if cc == "" {
					continue
				}
				k := schKey{ls, cc}
				schMap[k] = append(schMap[k], b.Schedules...)
			}

			for _, it := range batch {
				logf("%03d/%03d %s", it.idx+1, len(channels), it.ch)
				items := schMap[schKey{gk.localStation, it.channelCode}]
				it.ch.Programs = append(it.ch.Programs, parseKBSChannel(it.ch.ID, items)...)
			}
		}
	}
	return nil
}

func parseKBSChannel(channelID string, items []kbsScheduleItem) []*epg.Program {
	var order []string
	unique := make(map[string]*epg.Program, len(items))
	for _, sch := range items {
		prog, ok := parseKBSProgram(channelID, sch)
		if !ok {
			continue
		}
		key := sch.ScheduleUniqueID.String()
		if key == "" {
			key = fmt.Sprintf("%s|%s|%s", channelID, prog.StartTime.Format(time.RFC3339), prog.Title)
		}
		if _, exists := unique[key]; !exists {
			order = append(order, key)
		}
		unique[key] = prog
	}
	out := make([]*epg.Program, 0, len(order))
	for _, k := range order {
		out = append(out, unique[k])
	}
	return out
}

func parseKBSProgram(channelID string, sch kbsScheduleItem) (*epg.Program, bool) {
	day, err := epg.ParseYYYYMMDD(sch.ProgramPlannedDate.String())
	if err != nil {
		return nil, false
	}
	startTD, ok1 := epg.ParseTimeToDuration(sch.ProgramPlannedStart.String())
	endTD, ok2 := epg.ParseTimeToDuration(sch.ProgramPlannedEnd.String())
	if !ok1 || !ok2 {
		return nil, false
	}
	stime := day.Add(startTD)
	etime := day.Add(endTD)
	if etime.Before(stime) {
		etime = etime.Add(24 * time.Hour)
	}
	title := epg.NormText(sch.ProgramTitle)
	if title == "" {
		title = epg.NormText(sch.ProgrammingTableTitle)
	}
	if title == "" {
		return nil, false
	}
	prog := &epg.Program{
		ChannelID:   channelID,
		StartTime:   stime,
		EndTime:     etime,
		Title:       title,
		SubTitle:    sch.ProgramSubtitle,
		EpNum:       sch.ProgramSequenceNumber.String(),
		Rebroadcast: strings.Contains(sch.RerunClassification, "재"),
		Desc:        sch.ProgramIntention,
		PosterURL:   sch.ImageW,
	}
	if m := kbsDigitsRegex.FindString(sch.DeliberationGrade); m != "" {
		if r, err := strconv.Atoi(m); err == nil {
			prog.Rating = r
		}
	}
	if sch.ProgramActor != "" {
		prog.AddCast(strings.Split(sch.ProgramActor, ","))
	}
	if sch.ProgramStaff != "" {
		prog.AddCrew(strings.Split(sch.ProgramStaff, ","), "director")
	}
	return prog, true
}
