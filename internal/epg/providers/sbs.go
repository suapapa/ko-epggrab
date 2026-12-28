package providers

import (
	"context"
	"fmt"
	"time"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

var sbsSupportedChannels = map[string]string{
	"S01": "SBS",
	"S02": "ESPN",
	"S03": "Plus",
	"S04": "ETV",
	"S05": "Golf",
	"S06": "CNBC",
	"S07": "Power",
	"S08": "Love",
	"S11": "Fil",
	"S12": "Golf2",
	"S19": "DMB+Radio",
}

// SBS implements the SBS official schedule EPG provider.
type SBS struct{}

func (p *SBS) Spec() epg.ProviderSpec {
	return epg.ProviderSpec{
		Name:    "SBS",
		Referer: "https://www.sbs.co.kr/",
		TPS:     1.0,
	}
}

type sbsChannelResp struct {
	List []struct {
		ChannelID   string `json:"channelid"`
		ChannelName string `json:"channelname"`
		Type        string `json:"type"`
	} `json:"list"`
}

type sbsScheduleItem struct {
	Title        string  `json:"title"`
	Description  string  `json:"description"`
	ProgramImage string  `json:"program_image"`
	TargetAge    flexInt `json:"target_age"`
	StartTime    string  `json:"start_time"`
	EndTime      string  `json:"end_time"`
}

func (p *SBS) FetchChannels(ctx context.Context, client *epg.HTTPClient, _ epg.LogFunc) ([]*epg.ChannelInfo, error) {
	const u = "https://apis.sbs.co.kr/play-api/1.0/onair/channels"
	var resp sbsChannelResp
	if err := client.GetJSON(ctx, u, nil, &resp); err != nil {
		return nil, err
	}
	var out []*epg.ChannelInfo
	for _, ch := range resp.List {
		if _, ok := sbsSupportedChannels[ch.ChannelID]; !ok {
			continue
		}
		out = append(out, &epg.ChannelInfo{
			Name:      epg.NormText(ch.ChannelName),
			ServiceID: ch.ChannelID,
			Category:  epg.NormText(ch.Type),
		})
	}
	return out, nil
}

func (p *SBS) FetchPrograms(ctx context.Context, client *epg.HTTPClient, channels []*epg.Channel, fetchDays int, logf epg.LogFunc) error {
	today := epg.TodayKST()
	for idx, ch := range channels {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logf("%03d/%03d %s", idx+1, len(channels), ch)
		schedName, ok := sbsSupportedChannels[ch.ServiceID]
		if !ok {
			logf("WARN 지원하지 않는 SBS 채널 코드: %s", ch.ServiceID)
			continue
		}
		for nd := 0; nd < fetchDays; nd++ {
			day := today.AddDate(0, 0, nd)
			u := fmt.Sprintf("https://static.cloud.sbs.co.kr/schedule/%d/%d/%d/%s.json",
				day.Year(), int(day.Month()), day.Day(), schedName)
			var items []sbsScheduleItem
			if err := client.GetJSON(ctx, u, nil, &items); err != nil {
				logf("WARN 요청 실패 (%s %s): %v", ch, day.Format("2006-01-02"), err)
				continue
			}
			ch.Programs = append(ch.Programs, parseSBSDay(ch.ID, day, items)...)
		}
		ch.SetEndTimes()
	}
	return nil
}

func parseSBSDay(channelID string, day time.Time, items []sbsScheduleItem) []*epg.Program {
	out := make([]*epg.Program, 0, len(items))
	for _, item := range items {
		title := epg.NormText(item.Title)
		startTD, ok := epg.ParseTimeToDuration(item.StartTime)
		if title == "" || !ok {
			continue
		}
		stime := day.Add(startTD)
		var etime time.Time
		if endTD, ok := epg.ParseTimeToDuration(item.EndTime); ok {
			etime = day.Add(endTD)
			if !etime.After(stime) {
				etime = etime.Add(24 * time.Hour)
			}
		}
		out = append(out, &epg.Program{
			ChannelID: channelID,
			Title:     title,
			Desc:      item.Description,
			PosterURL: item.ProgramImage,
			Rating:    int(item.TargetAge),
			StartTime: stime,
			EndTime:   etime,
		})
	}
	return out
}
