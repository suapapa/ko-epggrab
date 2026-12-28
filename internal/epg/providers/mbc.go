package providers

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

var mbcDigitsRegex = regexp.MustCompile(`\d+`)

type mbcRequestSpec struct {
	path      string
	sType     string
	parserKey string
}

var mbcRequestSpecs = map[string]mbcRequestSpec{
	"MBC":     {path: "TV", sType: "ALL", parserKey: "tv"},
	"FM":      {path: "Radio", sType: "FM", parserKey: "radio"},
	"FM4U":    {path: "Radio", sType: "FM4U", parserKey: "radio"},
	"ALLTHAT": {path: "Radio", sType: "ALLTHAT", parserKey: "radio"},
	"MBCNET":  {path: "MBCPlus", sType: "MBCNET", parserKey: "mbcplus"},
}

// MBC implements the iMBC TV/Radio/MBCPlus EPG provider.
type MBC struct{}

func (p *MBC) Spec() epg.ProviderSpec {
	return epg.ProviderSpec{
		Name:    "MBC",
		Referer: "https://schedule.imbc.com/",
		TPS:     1.0,
	}
}

type mbcChannelItem struct {
	TypeTitle    string `json:"TypeTitle"`
	ScheduleCode string `json:"ScheduleCode"`
	Type         string `json:"Type"`
}

type mbcScheduleItem struct {
	Title        string     `json:"Title"`
	ProgramTitle string     `json:"ProgramTitle"`
	SubTitle     string     `json:"SubTitle"`
	Photo        string     `json:"Photo"`
	AgeRange     flexString `json:"AgeRange"`
	TargetAge    flexString `json:"TargetAge"`
	ScheduleDay  string     `json:"ScheduleDay"`
	BroadDate    string     `json:"BroadDate"`
	StartTime    string     `json:"StartTime"`
	EndTime      string     `json:"EndTime"`
}

func (p *MBC) FetchChannels(ctx context.Context, client *epg.HTTPClient, _ epg.LogFunc) ([]*epg.ChannelInfo, error) {
	const u = "https://control.imbc.com/Schedule/ONAIRWITHNVOD"
	var list []mbcChannelItem
	if err := client.GetJSON(ctx, u, nil, &list); err != nil {
		return nil, err
	}
	out := make([]*epg.ChannelInfo, 0, len(list))
	for _, ch := range list {
		out = append(out, &epg.ChannelInfo{
			Name:      epg.NormText(ch.TypeTitle),
			ServiceID: epg.NormText(ch.ScheduleCode),
			Category:  epg.NormText(ch.Type),
		})
	}
	return out, nil
}

func mbcSpecForCode(code string) (mbcRequestSpec, error) {
	if spec, ok := mbcRequestSpecs[code]; ok {
		return spec, nil
	}
	if strings.HasPrefix(code, "P_") {
		return mbcRequestSpec{path: "MBCPlus", sType: code, parserKey: "mbcplus"}, nil
	}
	return mbcRequestSpec{}, fmt.Errorf("unsupported MBC schedule code: %s", code)
}

func (p *MBC) FetchPrograms(ctx context.Context, client *epg.HTTPClient, channels []*epg.Channel, fetchDays int, logf epg.LogFunc) error {
	today := epg.TodayKST()
	for idx, ch := range channels {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logf("%03d/%03d %s", idx+1, len(channels), ch)
		spec, err := mbcSpecForCode(ch.ServiceID)
		if err != nil {
			logf("WARN %v", err)
			continue
		}
		endpoint := "https://control.imbc.com/Schedule/" + spec.path
		for nd := 0; nd < fetchDays; nd++ {
			day := today.AddDate(0, 0, nd)
			sDate := day.Format("20060102")
			params := url.Values{
				"sDate": {sDate},
				"sType": {spec.sType},
			}
			var items []mbcScheduleItem
			if err := client.GetJSON(ctx, endpoint, params, &items); err != nil {
				logf("WARN 요청 실패 (%s %s): %v", ch, sDate, err)
				continue
			}
			ch.Programs = append(ch.Programs, parseMBCDay(ch.ID, spec.parserKey, sDate, items)...)
		}
	}
	return nil
}

func parseMBCDay(channelID, parserKey, sDate string, items []mbcScheduleItem) []*epg.Program {
	var out []*epg.Program
	var prevStime time.Time

	for _, item := range items {
		var title, ageRaw string
		var day time.Time
		var err error

		switch parserKey {
		case "tv":
			title = epg.NormText(item.Title)
			ageRaw = item.AgeRange.String()
			day, err = epg.ParseYYYYMMDD(item.ScheduleDay)
		case "radio":
			title = epg.NormText(item.Title)
			day, err = epg.ParseYYYYMMDDDash(item.BroadDate)
		case "mbcplus":
			title = epg.NormText(item.ProgramTitle)
			ageRaw = item.TargetAge.String()
			day, err = epg.ParseYYYYMMDD(sDate)
		default:
			continue
		}
		if err != nil || title == "" {
			continue
		}
		startTD, ok1 := epg.ParseTimeToDuration(item.StartTime)
		endTD, ok2 := epg.ParseTimeToDuration(item.EndTime)
		if !ok1 || !ok2 {
			continue
		}
		stime := day.Add(startTD)
		etime := day.Add(endTD)
		if !etime.After(stime) {
			etime = etime.Add(24 * time.Hour)
		}
		if !prevStime.IsZero() && stime.Before(prevStime) {
			for stime.Before(prevStime) {
				stime = stime.Add(24 * time.Hour)
				etime = etime.Add(24 * time.Hour)
			}
		}
		prevStime = stime

		prog := &epg.Program{
			ChannelID: channelID,
			StartTime: stime,
			EndTime:   etime,
			Title:     title,
			SubTitle:  item.SubTitle,
			PosterURL: epg.NormText(item.Photo),
		}
		if m := mbcDigitsRegex.FindString(ageRaw); m != "" {
			if r, err := strconv.Atoi(m); err == nil {
				prog.Rating = r
			}
		}
		out = append(out, prog)
	}
	return out
}
