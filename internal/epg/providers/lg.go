package providers

import (
	"context"
	"net/url"
	"regexp"
	"time"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

var (
	lgGradeCode = map[string]int{
		"0": 0, "1": 7, "2": 12, "3": 15, "4": 19,
	}
	lgProgCate = map[string]string{
		"00": "영화",
		"02": "만화",
		"03": "드라마",
		"05": "스포츠",
		"06": "교육",
		"08": "연예/오락",
		"09": "공연/음악",
		"11": "다큐",
		"12": "뉴스/정보",
		"13": "라이프",
		"31": "기타",
	}
	lgTitleRegex = regexp.MustCompile(`^\s?(?:\[.*?\])?(.*?)(?:\[(.*)\])?\s?(?:\(([\d,]+)회\))?\s?(<재>)?$`)
)

// LG implements the LG U+ IPTV EPG provider.
type LG struct{}

func (p *LG) Spec() epg.ProviderSpec {
	return epg.ProviderSpec{
		Name:    "LG",
		Referer: "https://www.lguplus.com/iptv/channel-guide",
		TPS:     1.0,
	}
}

type lgResp struct {
	BrdGnreDtoList []struct {
		Code flexString `json:"urcBrdCntrTvChnlGnreCd"`
		Name string     `json:"urcBrdCntrTvChnlGnreNm"`
	} `json:"brdGnreDtoList"`
	BrdCntrTvChnlIDtoList []struct {
		Desc    string     `json:"urcBrdCntrTvChnlDscr"`
		No      flexString `json:"urcBrdCntrTvChnlNo"`
		ID      flexString `json:"urcBrdCntrTvChnlId"`
		GenreCd flexString `json:"urcBrdCntrTvChnlGnreCd"`
	} `json:"brdCntrTvChnlIDtoList"`
	BrdCntTvSchIDtoList []lgScheduleItem `json:"brdCntTvSchIDtoList"`
}

type lgScheduleItem struct {
	Title    string     `json:"brdPgmTitNm"`
	Desc     string     `json:"brdPgmDscr"`
	BrdDt    string     `json:"brdCntrTvChnlBrdDt"`
	StrtTme  string     `json:"epgStrtTme"`
	AgeGrdCd flexString `json:"brdWtchAgeGrdCd"`
	RsolNm   string     `json:"brdPgmRsolNm"`
	SubtYn   string     `json:"subtBrdYn"`
	ExplYn   string     `json:"explBrdYn"`
	SilaYn   string     `json:"silaBrdYn"`
	GnreCd   flexString `json:"urcBrdCntrTvSchdGnreCd"`
}

func (p *LG) FetchChannels(ctx context.Context, client *epg.HTTPClient, _ epg.LogFunc) ([]*epg.ChannelInfo, error) {
	const u = "https://www.lguplus.com/uhdc/fo/prdv/chnlgid/v1/tv-schedule-list"
	var resp lgResp
	if err := client.GetJSON(ctx, u, nil, &resp); err != nil {
		return nil, err
	}
	cate := map[string]string{"09": "성인"}
	for _, g := range resp.BrdGnreDtoList {
		cate[g.Code.String()] = epg.NormText(g.Name)
	}
	out := make([]*epg.ChannelInfo, 0, len(resp.BrdCntrTvChnlIDtoList))
	for _, ch := range resp.BrdCntrTvChnlIDtoList {
		out = append(out, &epg.ChannelInfo{
			Name:      epg.NormText(ch.Desc),
			No:        epg.NormText(ch.No.String()),
			ServiceID: epg.NormText(ch.ID.String()),
			Category:  cate[ch.GenreCd.String()],
		})
	}
	return out, nil
}

func (p *LG) FetchPrograms(ctx context.Context, client *epg.HTTPClient, channels []*epg.Channel, fetchDays int, logf epg.LogFunc) error {
	const u = "https://www.lguplus.com/uhdc/fo/prdv/chnlgid/v1/tv-schedule-list"
	days := clampFetchDays(fetchDays, 5, "LG", logf)
	today := epg.TodayKST()

	for idx, ch := range channels {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logf("%03d/%03d %s", idx+1, len(channels), ch)
		for nd := 0; nd < days; nd++ {
			day := today.AddDate(0, 0, nd)
			params := url.Values{
				"urcBrdCntrTvChnlId": {ch.ServiceID},
				"brdCntrTvChnlBrdDt": {day.Format("20060102")},
			}
			var resp lgResp
			if err := client.GetJSON(ctx, u, params, &resp); err != nil {
				logf("WARN 요청 실패 (%s %s): %v", ch, day.Format("2006-01-02"), err)
				continue
			}
			if len(resp.BrdCntTvSchIDtoList) == 0 {
				logf("WARN EPG 정보 없음 (%s %s), 이후 날짜 건너뜀", ch, day.Format("2006-01-02"))
				break
			}
			ch.Programs = append(ch.Programs, parseLGDay(ch.ID, resp.BrdCntTvSchIDtoList)...)
		}
		ch.SetEndTimes()
	}
	return nil
}

func parseLGDay(channelID string, items []lgScheduleItem) []*epg.Program {
	out := make([]*epg.Program, 0, len(items))
	for _, item := range items {
		stime, err := time.ParseInLocation("2006010215:04:05", item.BrdDt+item.StrtTme, epg.KST)
		if err != nil {
			continue
		}
		prog := &epg.Program{
			ChannelID: channelID,
			Title:     item.Title,
			Desc:      item.Desc,
			StartTime: stime,
			Rating:    lgGradeCode[item.AgeGrdCd.String()],
		}
		prog.AddExtra(item.RsolNm)
		if item.SubtYn == "Y" {
			prog.AddExtra("자막")
		}
		if item.ExplYn == "Y" {
			prog.AddExtra("화면해설")
		}
		if item.SilaYn == "Y" {
			prog.AddExtra("수화")
		}
		if m := lgTitleRegex.FindStringSubmatch(prog.Title); m != nil {
			prog.Title = m[1]
			prog.SubTitle = m[2]
			prog.EpNum = m[3]
			prog.Rebroadcast = m[4] != ""
		}
		if cat, ok := lgProgCate[item.GnreCd.String()]; ok {
			prog.AddCategory(cat)
		}
		out = append(out, prog)
	}
	return out
}
