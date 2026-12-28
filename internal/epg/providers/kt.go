package providers

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

var (
	ktCategories = []struct {
		id   string
		name string
	}{
		{"1", "UHD"},
		{"3", "홍보"},
		{"4", "지상파"},
		{"5", "홈쇼핑"},
		{"6", "종합편성"},
		{"8", "드라마/버라이어티"},
		{"10", "오락/음악"},
		{"12", "영화/시리즈"},
		{"137", "스포츠"},
		{"206", "취미/레저"},
		{"317", "애니/유아"},
		{"442", "교육"},
		{"446", "다큐/교양"},
		{"447", "뉴스/경제"},
		{"448", "공공/공익/정보"},
		{"449", "종교"},
		{"491", "오픈채널"},
		{"507", "유료"},
		{"508", "오디오"},
	}
	ktTitleRegex  = regexp.MustCompile(`^(?P<title>.*?)\s?(?:[\<\(]?(?P<part>\d+)부[\>\)]?)?$`)
	ktRatingRegex = regexp.MustCompile(`^([\d,]+)`)
)

// KT implements the KT Genie TV (tv.kt.com) EPG provider.
type KT struct{}

func (p *KT) Spec() epg.ProviderSpec {
	return epg.ProviderSpec{
		Name:    "KT",
		Referer: "https://tv.kt.com/",
		TPS:     1.0,
	}
}

func safeUnquote(s string) string {
	if u, err := url.PathUnescape(s); err == nil {
		return u
	}
	return s
}

func (p *KT) FetchChannels(ctx context.Context, client *epg.HTTPClient, logf epg.LogFunc) ([]*epg.ChannelInfo, error) {
	const u = "https://tv.kt.com/tv/channel/pChList.asp"
	var out []*epg.ChannelInfo
	for _, c := range ktCategories {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		form := url.Values{
			"ch_type":        {"1"},
			"parent_menu_id": {c.id},
		}
		text, err := client.PostFormText(ctx, u, form)
		if err != nil {
			logf("WARN 카테고리 %s 조회 실패: %v", c.name, err)
			continue
		}
		chs, err := parseKTChannelsHTML(text, c.name)
		if err != nil {
			logf("WARN HTML 파싱 실패 (%s): %v", c.name, err)
			continue
		}
		out = append(out, chs...)
	}
	return out, nil
}

func parseKTChannelsHTML(htmlStr, category string) ([]*epg.ChannelInfo, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return nil, err
	}
	var out []*epg.ChannelInfo
	doc.Find("li > a").Each(func(_ int, a *goquery.Selection) {
		span := a.Find("span.ch").First()
		if span.Length() == 0 {
			return
		}
		raw := strings.TrimSpace(safeUnquote(strings.TrimSpace(span.Text())))
		fields := strings.Fields(raw)
		if len(fields) < 2 {
			return
		}
		out = append(out, &epg.ChannelInfo{
			Name:      strings.Join(fields[1:], " "),
			No:        fields[0],
			ServiceID: fields[0],
			Category:  category,
		})
	})
	return out, nil
}

func (p *KT) FetchPrograms(ctx context.Context, client *epg.HTTPClient, channels []*epg.Channel, fetchDays int, logf epg.LogFunc) error {
	const u = "https://tv.kt.com/tv/channel/pSchedule.asp"
	today := epg.TodayKST()

	for idx, ch := range channels {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logf("%03d/%03d %s", idx+1, len(channels), ch)
		for nd := 0; nd < fetchDays; nd++ {
			day := today.AddDate(0, 0, nd)
			form := url.Values{
				"ch_type":       {"1"},
				"view_type":     {"1"},
				"service_ch_no": {ch.ServiceID},
				"seldate":       {day.Format("20060102")},
			}
			text, err := client.PostFormText(ctx, u, form)
			if err != nil {
				logf("WARN 요청 실패 (%s %s): %v", ch, day.Format("2006-01-02"), err)
				continue
			}
			progs, err := parseKTDayHTML(ch.ID, text, day)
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

func parseKTDayHTML(channelID, rawHTML string, day time.Time) ([]*epg.Program, error) {
	decoded := safeUnquote(rawHTML)
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(decoded))
	if err != nil {
		return nil, err
	}
	var out []*epg.Program
	doc.Find("tbody tr").Each(func(_ int, row *goquery.Selection) {
		cells := row.Find("td")
		if cells.Length() < 4 {
			return
		}
		hourStr := strings.TrimSpace(cells.Eq(0).Text())
		hour, err := strconv.Atoi(hourStr)
		if err != nil {
			return
		}
		mins := cells.Eq(1).Find("p")
		progs := cells.Eq(2).Find("p")
		cats := cells.Eq(3).Find("p")
		n := mins.Length()
		if progs.Length() < n {
			n = progs.Length()
		}
		if cats.Length() < n {
			n = cats.Length()
		}
		for i := 0; i < n; i++ {
			minStr := strings.TrimSpace(mins.Eq(i).Text())
			minute, err := strconv.Atoi(minStr)
			if err != nil {
				continue
			}
			progSel := progs.Eq(i)
			title := strings.TrimSpace(strings.ReplaceAll(progSel.Text(), "방송중 ", ""))
			if title == "" {
				continue
			}
			prog := &epg.Program{
				ChannelID: channelID,
				StartTime: day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute),
				Title:     title,
			}
			if m := ktTitleRegex.FindStringSubmatch(prog.Title); m != nil {
				prog.Title = strings.TrimSpace(m[1])
				if m[2] != "" {
					prog.PartNum = m[2]
					prog.Title += " (" + m[2] + "부)"
				}
			}
			prog.AddCategory(cats.Eq(i).Text())
			progSel.Find("img[alt]").Each(func(_ int, img *goquery.Selection) {
				alt, _ := img.Attr("alt")
				if !strings.Contains(alt, "시청 가능") {
					return
				}
				if gm := ktRatingRegex.FindStringSubmatch(alt); gm != nil {
					if r, err := strconv.Atoi(strings.ReplaceAll(gm[1], ",", "")); err == nil {
						prog.Rating = r
					}
				}
			})
			out = append(out, prog)
		}
	})
	return out, nil
}
