package providers

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

var (
	skGenreCode = map[string]string{
		"1":  "드라마",
		"2":  "영화",
		"4":  "만화",
		"8":  "스포츠",
		"9":  "교육",
		"11": "홈쇼핑",
		"13": "예능",
		"14": "시사/다큐",
		"15": "음악",
		"16": "라이프",
		"17": "교양",
		"18": "뉴스",
	}
	skTitleRegex = regexp.MustCompile(`^(.*?)(\(([\d,]+)회\))?(<(.*)>)?(\((재)\))?$`)
)

// SK implements the SK Btv (bworld) EPG provider.
type SK struct{}

func (p *SK) Spec() epg.ProviderSpec {
	return epg.ProviderSpec{
		Name:    "SK",
		Referer: "https://www.bworld.co.kr/",
		TPS:     1.0,
	}
}

type skChannelListResp struct {
	Result []struct {
		Depth flexString `json:"depth"`
		MName string     `json:"mname"`
		ChNo  flexString `json:"chNo"`
		IDSvc flexString `json:"idSvc"`
	} `json:"result"`
}

func (p *SK) FetchChannels(ctx context.Context, client *epg.HTTPClient, _ epg.LogFunc) ([]*epg.ChannelInfo, error) {
	const u = "https://www.bworld.co.kr/services/channel-lineup/realtime_list"
	var resp skChannelListResp
	if err := client.GetJSON(ctx, u, nil, &resp); err != nil {
		return nil, err
	}
	if len(resp.Result) == 0 {
		return nil, fmt.Errorf("empty channel list from %s", u)
	}
	var out []*epg.ChannelInfo
	var cName string
	for _, x := range resp.Result {
		switch x.Depth.String() {
		case "1":
			cName = epg.NormText(x.MName)
		case "2":
			if cName != "" && cName != "프로모션" {
				out = append(out, &epg.ChannelInfo{
					Name:      epg.NormText(html.UnescapeString(x.MName)),
					No:        epg.NormText(x.ChNo.String()),
					ServiceID: epg.NormText(x.IDSvc.String()),
					Category:  cName,
				})
			}
		}
	}
	return out, nil
}

type skScheduleResp struct {
	Result struct {
		ChnlFrmtInfoList []skScheduleItem `json:"chnlFrmtInfoList"`
	} `json:"result"`
}

type skScheduleItem struct {
	EventDt      string     `json:"eventDt"`
	NMTitle      string     `json:"nmTitle"`
	CDRating     flexString `json:"cdRating"`
	DtEventStart string     `json:"dtEventStart"`
	DtEventEnd   string     `json:"dtEventEnd"`
	CDGenre      flexString `json:"cdGenre"`
	NMSynop      string     `json:"nmSynop"`
}

func (p *SK) FetchPrograms(ctx context.Context, client *epg.HTTPClient, channels []*epg.Channel, fetchDays int, logf epg.LogFunc) error {
	const u = "https://www.bworld.co.kr/services/live-schedule/btv-channel/week-frmt-list"
	days := clampFetchDays(fetchDays, 3, "SK", logf)
	today := epg.TodayKST()
	stdDt := today.Format("20060102")

	for idx, ch := range channels {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logf("%03d/%03d %s", idx+1, len(channels), ch)
		params := url.Values{
			"idSvc": {ch.ServiceID},
			"stdDt": {stdDt},
			"gubun": {"week"},
		}
		var resp skScheduleResp
		if err := client.GetJSON(ctx, u, params, &resp); err != nil {
			logf("WARN 응답 실패 (%s): %v", ch, err)
			continue
		}
		for nd := 0; nd < days; nd++ {
			dayStr := today.AddDate(0, 0, nd).Format("20060102")
			ch.Programs = append(ch.Programs, parseSKDay(ch.ID, resp.Result.ChnlFrmtInfoList, dayStr)...)
		}
	}
	return nil
}

func parseSKDay(channelID string, items []skScheduleItem, dayYMD string) []*epg.Program {
	var out []*epg.Program
	for _, info := range items {
		if info.EventDt != dayYMD {
			continue
		}
		stime, err := time.ParseInLocation("20060102150405", info.DtEventStart, epg.KST)
		if err != nil {
			continue
		}
		etime, err := time.ParseInLocation("20060102150405", info.DtEventEnd, epg.KST)
		if err != nil {
			continue
		}
		prog := &epg.Program{
			ChannelID: channelID,
			Title:     info.NMTitle,
			StartTime: stime,
			EndTime:   etime,
			Desc:      info.NMSynop,
		}
		if m := skTitleRegex.FindStringSubmatch(prog.Title); m != nil {
			prog.Title = m[1]
			prog.EpNum = m[3]
			prog.SubTitle = m[5]
			prog.Rebroadcast = m[7] != ""
		}
		if r, err := strconv.Atoi(info.CDRating.String()); err == nil {
			prog.Rating = r
		}
		if genre, ok := skGenreCode[info.CDGenre.String()]; ok {
			prog.AddCategory(genre)
		}
		out = append(out, prog)
	}
	return out
}
