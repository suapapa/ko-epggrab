package providers

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

var spotvTitleRegex = regexp.MustCompile(`^\s?(?:\[(.*?)\])?\s?(.*?)\s?(?:[\(<](.*)[\)>])?\s?(?:-(\d+))?\s?(?:<?([\d,]+)회>?)?\s?$`)

// SPOTV implements the SPOTV NOW EPG provider.
type SPOTV struct{}

func (p *SPOTV) Spec() epg.ProviderSpec {
	return epg.ProviderSpec{
		Name:    "SPOTV",
		Referer: "https://www.spotvnow.co.kr/channel",
		TPS:     1.0,
	}
}

type spotvChannel struct {
	ID   flexString `json:"id"`
	Name string     `json:"name"`
	Logo string     `json:"logo"`
}

type spotvProgram struct {
	ChannelID flexString `json:"channelId"`
	Title     string     `json:"title"`
	StartTime string     `json:"startTime"`
	EndTime   string     `json:"endTime"`
	Type      flexInt    `json:"type"`
}

func (p *SPOTV) FetchChannels(ctx context.Context, client *epg.HTTPClient, _ epg.LogFunc) ([]*epg.ChannelInfo, error) {
	const u = "https://www.spotvnow.co.kr/api/v3/channel"
	var list []spotvChannel
	if err := client.GetJSON(ctx, u, nil, &list); err != nil {
		return nil, err
	}
	out := make([]*epg.ChannelInfo, 0, len(list))
	for _, ch := range list {
		out = append(out, &epg.ChannelInfo{
			Name:      epg.NormText(ch.Name),
			ServiceID: epg.NormText(ch.ID.String()),
			IconURL:   epg.NormText(ch.Logo),
		})
	}
	return out, nil
}

func (p *SPOTV) FetchPrograms(ctx context.Context, client *epg.HTTPClient, channels []*epg.Channel, fetchDays int, logf epg.LogFunc) error {
	days := clampFetchDays(fetchDays, 5, "SPOTV", logf)
	today := epg.TodayKST()

	var raw []spotvProgram
	for nd := 0; nd < days; nd++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		day := today.AddDate(0, 0, nd)
		u := fmt.Sprintf("https://www.spotvnow.co.kr/api/v3/program/%s", day.Format("2006-01-02"))
		var list []spotvProgram
		if err := client.GetJSON(ctx, u, nil, &list); err != nil {
			logf("WARN 요청 실패 (%s): %v", day.Format("2006-01-02"), err)
			continue
		}
		raw = append(raw, list...)
	}

	// Deduplicate across day boundaries.
	type dedupKey struct {
		chID, start, end string
	}
	seen := make(map[dedupKey]bool, len(raw))
	byCh := make(map[string][]spotvProgram)
	for _, item := range raw {
		k := dedupKey{item.ChannelID.String(), item.StartTime, item.EndTime}
		if seen[k] {
			continue
		}
		seen[k] = true
		byCh[item.ChannelID.String()] = append(byCh[item.ChannelID.String()], item)
	}

	for idx, ch := range channels {
		logf("%03d/%03d %s", idx+1, len(channels), ch)
		items := byCh[ch.ServiceID]
		if len(items) == 0 {
			logf("WARN EPG 정보가 없거나 없는 채널입니다: %s", ch)
			continue
		}
		ch.Programs = append(ch.Programs, parseSPOTVChannel(ch.ID, items)...)
	}
	return nil
}

func parseSPOTVChannel(channelID string, items []spotvProgram) []*epg.Program {
	out := make([]*epg.Program, 0, len(items))
	for _, item := range items {
		startParts := strings.SplitN(strings.TrimSpace(item.StartTime), " ", 2)
		if len(startParts) != 2 {
			continue
		}
		startDay, err := epg.ParseYYYYMMDDDash(startParts[0])
		if err != nil {
			continue
		}
		startTD, ok := epg.ParseTimeToDuration(startParts[1])
		if !ok {
			continue
		}
		stime := startDay.Add(startTD)

		var etime = epg.DateKST(stime.Year(), stime.Month(), stime.Day()).AddDate(0, 0, 1)
		if etStr := strings.TrimSpace(item.EndTime); etStr != "" {
			endParts := strings.SplitN(etStr, " ", 2)
			if len(endParts) == 2 {
				if endDay, err := epg.ParseYYYYMMDDDash(endParts[0]); err == nil {
					if endTD, ok := epg.ParseTimeToDuration(endParts[1]); ok {
						etime = endDay.Add(endTD)
					}
				}
			}
		}
		if stime.Equal(etime) {
			continue
		}

		prog := &epg.Program{
			ChannelID:   channelID,
			Title:       item.Title,
			StartTime:   stime,
			EndTime:     etime,
			Rebroadcast: int(item.Type) == 300,
		}
		if m := spotvTitleRegex.FindStringSubmatch(prog.Title); m != nil {
			prog.Title = m[2]
			var subs []string
			if m[1] != "" {
				subs = append(subs, m[1])
			}
			if m[3] != "" {
				sub := strings.ReplaceAll(strings.ReplaceAll(m[3], ")(", ", "), ") (", ", ")
				subs = append(subs, sub)
			}
			titleSub := strings.Join(subs, ", ")
			if m[4] != "" {
				titleSub += "-" + m[4]
			}
			prog.SubTitle = titleSub
			prog.EpNum = m[5]
		}
		out = append(out, prog)
	}
	return out
}
