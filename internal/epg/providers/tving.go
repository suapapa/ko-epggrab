package providers

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

var (
	tvingPriorityImgCode = []string{"CAIC2300", "CAIC1600", "CAIC0100", "CAIC0400"}
	tvingGradeCode       = map[string]int{
		"CPTG0100": 0,
		"CPTG0200": 7,
		"CPTG0300": 12,
		"CPTG0400": 15,
		"CPTG0500": 19,
		"CMMG0100": 0,
		"CMMG0200": 12,
		"CMMG0300": 15,
		"CMMG0400": 19,
	}
)

// TVING implements the TVING live schedule EPG provider.
type TVING struct{}

func (p *TVING) Spec() epg.ProviderSpec {
	return epg.ProviderSpec{
		Name:    "TVING",
		Referer: "https://www.tving.com/schedule/main.do",
		TPS:     3.0,
	}
}

const tvingAPIURL = "https://api.tving.com/v2/media/schedules"

func tvingBaseParams() url.Values {
	return url.Values{
		"pageNo":         {"1"},
		"pageSize":       {"20"},
		"order":          {"chno"},
		"scope":          {"all"},
		"adult":          {"all"},
		"free":           {"all"},
		"screenCode":     {"CSSD0100"},
		"networkCode":    {"CSND0900"},
		"osCode":         {"CSOD0900"},
		"teleCode":       {"CSCD0900"},
		"apiKey":         {"1e7952d0917d6aab1f0293a063697610"},
	}
}

type tvingResp struct {
	Header struct {
		Status int `json:"status"`
	} `json:"header"`
	Body struct {
		HasMore string            `json:"has_more"`
		Result  []tvingChSchedule `json:"result"`
	} `json:"body"`
}

type tvingImage struct {
	Code string `json:"code"`
	URL  string `json:"url"`
	URL2 string `json:"url2"`
}

type tvingLangText struct {
	Ko string `json:"ko"`
	En string `json:"en"`
}

type tvingChSchedule struct {
	ChannelCode string          `json:"channel_code"`
	ChannelName tvingLangText   `json:"channel_name"`
	Image       []tvingImage    `json:"image"`
	Schedules   []tvingSchedule `json:"schedules"`
}

type tvingMedia struct {
	GradeCode     string         `json:"grade_code"`
	Name          tvingLangText  `json:"name"`
	Category1Name *tvingLangText `json:"category1_name"`
	Category2Name *tvingLangText `json:"category2_name"`
	Actor         []string       `json:"actor"`
	Director      []string       `json:"director"`
	Image         []tvingImage   `json:"image"`
	Synopsis      tvingLangText  `json:"synopsis"`
	Story         tvingLangText  `json:"story"`
}

type tvingSchedule struct {
	BroadcastStartTime flexString `json:"broadcast_start_time"`
	BroadcastEndTime   flexString `json:"broadcast_end_time"`
	RerunYN            string     `json:"rerun_yn"`
	Channel            struct {
		CategoryName tvingLangText `json:"category_name"`
	} `json:"channel"`
	Movie   *tvingMedia `json:"movie"`
	Program *tvingMedia `json:"program"`
	Episode *struct {
		Frequency flexInt        `json:"frequency"`
		Synopsis  *tvingLangText `json:"synopsis"`
	} `json:"episode"`
}

func tvingGetPaginated(ctx context.Context, client *epg.HTTPClient, extra url.Values) ([]tvingChSchedule, error) {
	params := tvingBaseParams()
	for k, vs := range extra {
		params[k] = vs
	}
	var all []tvingChSchedule
	for page := 1; ; page++ {
		params.Set("pageNo", strconv.Itoa(page))
		var resp tvingResp
		if err := client.GetJSON(ctx, tvingAPIURL, params, &resp); err != nil {
			return nil, err
		}
		if resp.Header.Status != 200 {
			return nil, fmt.Errorf("tving API status %d", resp.Header.Status)
		}
		all = append(all, resp.Body.Result...)
		if resp.Body.HasMore != "Y" {
			break
		}
	}
	return all, nil
}

func tvingIconURL(images []tvingImage) string {
	for _, code := range tvingPriorityImgCode {
		for _, img := range images {
			if img.Code != code {
				continue
			}
			u := img.URL
			if u == "" {
				u = img.URL2
			}
			if u != "" {
				return "https://image.tving.com" + u
			}
		}
	}
	return ""
}

func (p *TVING) FetchChannels(ctx context.Context, client *epg.HTTPClient, _ epg.LogFunc) ([]*epg.ChannelInfo, error) {
	now := epg.NowKST()
	dayStr := now.Format("20060102")
	params := url.Values{
		"broadDate":      {dayStr},
		"broadcastDate":  {dayStr},
		"startBroadTime": {fmt.Sprintf("%02d0000", now.Hour())},
		"endBroadTime":   {fmt.Sprintf("%02d0000", now.Add(3*time.Hour).Hour())},
	}
	res, err := tvingGetPaginated(ctx, client, params)
	if err != nil {
		return nil, err
	}
	var out []*epg.ChannelInfo
	for _, ch := range res {
		if len(ch.Schedules) == 0 {
			continue
		}
		out = append(out, &epg.ChannelInfo{
			Name:      epg.NormText(ch.ChannelName.Ko),
			IconURL:   tvingIconURL(ch.Image),
			ServiceID: epg.NormText(ch.ChannelCode),
			Category:  epg.NormText(ch.Schedules[0].Channel.CategoryName.Ko),
		})
	}
	return out, nil
}

func (p *TVING) FetchPrograms(ctx context.Context, client *epg.HTTPClient, channels []*epg.Channel, fetchDays int, logf epg.LogFunc) error {
	now := epg.NowKST()
	today := epg.TodayKST()

	for offset := 0; offset < len(channels); offset += 20 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		end := offset + 20
		if end > len(channels) {
			end = len(channels)
		}
		batch := channels[offset:end]

		codes := make([]string, len(batch))
		for i, ch := range batch {
			codes[i] = strings.TrimSpace(ch.ServiceID)
		}
		chCodeParam := strings.Join(codes, ",")
		schedMap := make(map[string][]tvingSchedule, len(batch))

		for nd := 0; nd < fetchDays; nd++ {
			dayStr := today.AddDate(0, 0, nd).Format("20060102")
			for slot := 0; slot < 8; slot++ {
				if nd == 0 && (slot+1)*3 < now.Hour() {
					continue
				}
				params := url.Values{
					"channelCode":    {chCodeParam},
					"broadDate":      {dayStr},
					"broadcastDate":  {dayStr},
					"startBroadTime": {fmt.Sprintf("%02d0000", slot*3)},
					"endBroadTime":   {fmt.Sprintf("%02d0000", slot*3+3)},
				}
				res, err := tvingGetPaginated(ctx, client, params)
				if err != nil {
					logf("WARN 요청 실패 (day=%s slot=%d): %v", dayStr, slot, err)
					continue
				}
				for _, ch := range res {
					toAppend := ch.Schedules
					if len(toAppend) == 0 {
						continue
					}
					existing := schedMap[ch.ChannelCode]
					if len(existing) > 0 {
						last := existing[len(existing)-1]
						first := toAppend[0]
						if last.BroadcastStartTime == first.BroadcastStartTime && last.BroadcastEndTime == first.BroadcastEndTime {
							toAppend = toAppend[1:]
						}
					}
					schedMap[ch.ChannelCode] = append(existing, toAppend...)
				}
			}
		}

		for idx, ch := range batch {
			logf("%03d/%03d %s", offset+idx+1, len(channels), ch)
			ch.Programs = append(ch.Programs, parseTVINGChannel(ch.ID, schedMap[ch.ServiceID])...)
		}
	}
	return nil
}

func parseTVINGChannel(channelID string, schedules []tvingSchedule) []*epg.Program {
	out := make([]*epg.Program, 0, len(schedules))
	for _, sch := range schedules {
		stime, err := time.ParseInLocation("20060102150405", sch.BroadcastStartTime.String(), epg.KST)
		if err != nil {
			continue
		}
		etime, err := time.ParseInLocation("20060102150405", sch.BroadcastEndTime.String(), epg.KST)
		if err != nil {
			continue
		}
		media := sch.Program
		imgCode := "CAIP0900"
		isMovie := false
		if sch.Movie != nil {
			media = sch.Movie
			imgCode = "CAIM2100"
			isMovie = true
		}
		if media == nil {
			continue
		}

		prog := &epg.Program{
			ChannelID:   channelID,
			StartTime:   stime,
			EndTime:     etime,
			Rebroadcast: sch.RerunYN == "Y",
			Rating:      tvingGradeCode[media.GradeCode],
			Title:       media.Name.Ko,
			SubTitle:    media.Name.En,
		}
		if media.Category1Name != nil {
			prog.AddCategory(media.Category1Name.Ko)
		}
		if media.Category2Name != nil {
			prog.AddCategory(media.Category2Name.Ko)
		}
		prog.AddCast(media.Actor)
		prog.AddCrew(media.Director, "director")
		for _, img := range media.Image {
			if img.Code == imgCode && img.URL != "" {
				prog.PosterURL = "https://image.tving.com" + img.URL
				break
			}
		}
		if isMovie {
			prog.Desc = media.Story.Ko
		} else {
			prog.Desc = media.Synopsis.Ko
		}
		if sch.Episode != nil {
			if freq := int(sch.Episode.Frequency); freq != 0 {
				prog.EpNum = strconv.Itoa(freq)
			}
			if sch.Episode.Synopsis != nil && sch.Episode.Synopsis.Ko != "" {
				prog.Desc = sch.Episode.Synopsis.Ko
			}
		}
		out = append(out, prog)
	}
	return out
}
