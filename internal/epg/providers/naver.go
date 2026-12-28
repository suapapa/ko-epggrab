package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

var naverCategories = []struct {
	name string
	u1   string
}{
	{"지상파", "100"},
	{"종합 편성", "500"},
	{"케이블", "200"},
	{"스카이라이프", "300"},
	{"해외위성", "9000"},
	{"라디오", "400"},
}

const naverSearchURL = "https://m.search.naver.com/p/csearch/content/nqapirender.nhn"

// NAVER implements the Naver search broadcast schedule EPG provider.
type NAVER struct{}

func (p *NAVER) Spec() epg.ProviderSpec {
	return epg.ProviderSpec{
		Name:    "NAVER",
		Referer: "https://m.search.naver.com/search.naver?where=m&query=%ED%8E%B8%EC%84%B1%ED%91%9C",
		TPS:     1.0,
	}
}

// flexHTML decodes either a JSON string or a JSON array of strings into one HTML string.
type flexHTML string

func (h *flexHTML) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*h = ""
		return nil
	}
	if b[0] == '[' {
		var parts []string
		if err := json.Unmarshal(b, &parts); err != nil {
			return err
		}
		*h = flexHTML(strings.Join(parts, ""))
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*h = flexHTML(s)
	return nil
}

type naverAPIResp struct {
	StatusCode string   `json:"statusCode"`
	DataHTML   flexHTML `json:"dataHtml"`
}

func (p *NAVER) FetchChannels(ctx context.Context, client *epg.HTTPClient, logf epg.LogFunc) ([]*epg.ChannelInfo, error) {
	var out []*epg.ChannelInfo
	for _, c := range naverCategories {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		params := url.Values{
			"key":   {"ScheduleChannelList"},
			"where": {"nexearch"},
			"pkid":  {"66"},
			"u1":    {c.u1},
		}
		var resp naverAPIResp
		if err := client.GetJSON(ctx, naverSearchURL, params, &resp); err != nil {
			logf("WARN 카테고리 %s 조회 실패: %v", c.name, err)
			continue
		}
		if !strings.EqualFold(resp.StatusCode, "success") {
			logf("WARN 유효하지 않은 응답 (%s): %s", c.name, resp.StatusCode)
			continue
		}
		chs, err := parseNaverChannelsHTML(string(resp.DataHTML), c.name)
		if err != nil {
			logf("WARN HTML 파싱 실패 (%s): %v", c.name, err)
			continue
		}
		out = append(out, chs...)
	}
	return out, nil
}

func parseNaverChannelsHTML(htmlStr, category string) ([]*epg.ChannelInfo, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return nil, err
	}
	var out []*epg.ChannelInfo
	doc.Find(`li[class="item"]`).Each(func(_ int, s *goquery.Selection) {
		svcID, ok := s.Find(`div > div[data-cid]`).First().Attr("data-cid")
		if !ok || strings.TrimSpace(svcID) == "" {
			return
		}
		name := epg.NormText(s.Find(`div[class="channel_name"] > a`).First().Text())
		if name == "" {
			return
		}
		out = append(out, &epg.ChannelInfo{
			Name:      name,
			ServiceID: strings.TrimSpace(svcID),
			Category:  category,
		})
	})
	return out, nil
}

func (p *NAVER) FetchPrograms(ctx context.Context, client *epg.HTTPClient, channels []*epg.Channel, fetchDays int, logf epg.LogFunc) error {
	today := epg.TodayKST()
	for idx, ch := range channels {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logf("%03d/%03d %s", idx+1, len(channels), ch)
		for nd := 0; nd < fetchDays; nd++ {
			day := today.AddDate(0, 0, nd)
			params := url.Values{
				"key":   {"SingleChannelDailySchedule"},
				"where": {"m"},
				"pkid":  {"66"},
				"u1":    {ch.ServiceID},
				"u2":    {day.Format("20060102")},
			}
			var resp naverAPIResp
			if err := client.GetJSON(ctx, naverSearchURL, params, &resp); err != nil {
				logf("WARN 요청 실패 (%s %s): %v", ch, day.Format("2006-01-02"), err)
				continue
			}
			if !strings.EqualFold(resp.StatusCode, "success") {
				logf("WARN 유효하지 않은 응답 (%s %s): %s", ch, day.Format("2006-01-02"), resp.StatusCode)
				continue
			}
			progs, err := parseNaverDayHTML(ch.ID, string(resp.DataHTML), day)
			if err != nil {
				logf("WARN 파싱 실패 (%s %s): %v", ch, day.Format("2006-01-02"), err)
				continue
			}
			ch.Programs = append(ch.Programs, progs...)
		}
		ch.SetEndTimes()
	}
	return nil
}

func parseNaverDayHTML(channelID, htmlStr string, day time.Time) ([]*epg.Program, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return nil, err
	}
	var out []*epg.Program
	doc.Find("li.list").Each(func(_ int, row *goquery.Selection) {
		divs := row.Find("div")
		if divs.Length() < 5 {
			return
		}
		timeStr := strings.TrimSpace(divs.Eq(1).Text())
		td, ok := epg.ParseTimeToDuration(timeStr)
		if !ok {
			return
		}
		title := strings.TrimSpace(html.UnescapeString(divs.Eq(4).Text()))
		if title == "" {
			return
		}
		prog := &epg.Program{
			ChannelID: channelID,
			StartTime: day.Add(td),
			Title:     title,
		}
		divs.Eq(3).Find("span").Each(func(_ int, sp *goquery.Selection) {
			txt := strings.TrimSpace(sp.Text())
			if sp.HasClass("ico_age") {
				ageStr := strings.TrimSuffix(txt, "세")
				if r, err := strconv.Atoi(ageStr); err == nil {
					prog.Rating = r
				}
			} else if sp.HasClass("re") {
				prog.Rebroadcast = true
			} else {
				prog.AddExtra(txt)
			}
		})
		if divs.Length() > 5 {
			prog.SubTitle = strings.TrimSpace(divs.Eq(5).Text())
		}
		out = append(out, prog)
	})
	return out, nil
}
