package providers

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

var (
	daumCategories = []string{"지상파", "종합편성", "케이블", "스카이라이프", "해외위성", "라디오"}
	daumTitleRegex = regexp.MustCompile(`^(?P<title>.*?)\s?(?:[\<\(]?(?P<part>\d{1})부[\>\)]?)?\s?(?:<(?P<subname1>.*)>)?\s?(?:(?P<epnum>\d+)회)?\s?(?:<(?P<subname2>.*)>)?$`)
)

const daumSearchBaseURL = "https://search.daum.net/search"

// DAUM implements the Daum search broadcast schedule EPG provider.
type DAUM struct{}

func (p *DAUM) Spec() epg.ProviderSpec {
	return epg.ProviderSpec{
		Name: "DAUM",
		TPS:  1.0,
	}
}

func daumSearchParams(query string) url.Values {
	return url.Values{
		"DA":        {"B3T"},
		"w":         {"tot"},
		"rtmaxcoll": {"B3T"},
		"q":         {query},
	}
}

func (p *DAUM) FetchChannels(ctx context.Context, client *epg.HTTPClient, logf epg.LogFunc) ([]*epg.ChannelInfo, error) {
	var out []*epg.ChannelInfo
	for _, cat := range daumCategories {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		text, err := client.GetText(ctx, daumSearchBaseURL, daumSearchParams(cat+" 편성표"))
		if err != nil {
			logf("WARN 카테고리 %s 조회 실패: %v", cat, err)
			continue
		}
		chs, err := parseDaumChannelsHTML(text, cat)
		if err != nil {
			logf("WARN HTML 파싱 실패 (%s): %v", cat, err)
			continue
		}
		out = append(out, chs...)
	}
	return out, nil
}

func parseDaumChannelsHTML(htmlStr, category string) ([]*epg.ChannelInfo, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return nil, err
	}
	if doc.Find(`[disp-attr="B3T"]`).Length() == 0 {
		return nil, nil
	}
	var names []string
	doc.Find(`#channelNaviLayer > div[class^="layer_tv layer_all"] ul > li`).Each(func(_ int, s *goquery.Selection) {
		if t := epg.NormText(s.Text()); t != "" {
			names = append(names, t)
		}
	})
	if len(names) == 0 {
		doc.Find(`div[class="wrap_sub"] > span > a`).Each(func(_ int, s *goquery.Selection) {
			if t := epg.NormText(s.Text()); t != "" {
				names = append(names, t)
			}
		})
	}
	svcCate := strings.ReplaceAll(category, "스카이라이프", "SKYLIFE")
	out := make([]*epg.ChannelInfo, 0, len(names))
	for _, name := range names {
		out = append(out, &epg.ChannelInfo{
			Name:      name,
			ServiceID: svcCate + " " + name,
			Category:  category,
		})
	}
	return out, nil
}

func (p *DAUM) FetchPrograms(ctx context.Context, client *epg.HTTPClient, channels []*epg.Channel, _ int, logf epg.LogFunc) error {
	now := epg.NowKST()
	for idx, ch := range channels {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logf("%03d/%03d %s", idx+1, len(channels), ch)
		query := strings.ReplaceAll(ch.ServiceID, "홈&쇼핑", "홈앤쇼핑") + " 편성표"
		text, err := client.GetText(ctx, daumSearchBaseURL, daumSearchParams(query))
		if err != nil {
			logf("WARN 요청 실패 (%s): %v", ch, err)
			continue
		}
		progs, err := parseDaumScheduleHTML(ch.ID, text, now)
		if err != nil {
			logf("WARN %v: %s", err, ch)
			continue
		}
		ch.Programs = append(ch.Programs, progs...)
		ch.SetEndTimes()
	}
	return nil
}

func parseDaumScheduleHTML(channelID, htmlStr string, now time.Time) ([]*epg.Program, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return nil, err
	}
	if doc.Find(`[disp-attr="B3T"]`).Length() == 0 {
		return nil, fmt.Errorf("EPG 정보가 없거나 없는 채널입니다")
	}
	days := doc.Find(`div[class="tbl_head head_type2"] > span > span[class="date"]`)
	if days.Length() == 0 {
		return nil, fmt.Errorf("방송 일자 정보를 찾지 못했습니다")
	}

	firstDateText := strings.TrimSpace(days.First().Text())
	baseDate, err := time.ParseInLocation("2006 01.02", fmt.Sprintf("%d %s", now.Year(), firstDateText), epg.KST)
	if err != nil {
		return nil, fmt.Errorf("방송 일자 파싱 실패 (%s): %w", firstDateText, err)
	}
	if baseDate.After(now) {
		baseDate = baseDate.AddDate(-1, 0, 0)
	}

	var out []*epg.Program
	for nd := 0; nd < days.Length(); nd++ {
		sel := fmt.Sprintf(`#tvProgramListWrap > table > tbody > tr > td:nth-of-type(%d)`, nd+1)
		hours := doc.Find(sel)
		if hours.Length() != 24 {
			return nil, fmt.Errorf("24개의 시간 행이 있어야 합니다 (현재: %d)", hours.Length())
		}
		hours.Each(func(nh int, hourSel *goquery.Selection) {
			hourSel.Find("dl").Each(func(_ int, dl *goquery.Selection) {
				minText := strings.TrimSpace(dl.Find("dt").First().Text())
				nm, err := strconv.Atoi(minText)
				if err != nil {
					return
				}
				prog := &epg.Program{
					ChannelID: channelID,
					StartTime: baseDate.AddDate(0, 0, nd).Add(time.Duration(nh)*time.Hour + time.Duration(nm)*time.Minute),
				}
				dl.Find("dd > a").Each(func(_ int, a *goquery.Selection) {
					prog.Title = strings.TrimSpace(a.Text())
				})
				dl.Find("dd > span").Each(func(_ int, sp *goquery.Selection) {
					classVal := strings.TrimSpace(sp.AttrOr("class", ""))
					switch {
					case classVal == "":
						prog.Title = strings.TrimSpace(sp.Text())
					case strings.Contains(classVal, "ico_re"):
						prog.Rebroadcast = true
					case strings.Contains(classVal, "ico_rate"):
						parts := strings.SplitN(classVal, "ico_rate", 2)
						if len(parts) == 2 {
							rateToken := strings.Fields(parts[1])
							if len(rateToken) > 0 {
								if r, err := strconv.Atoi(rateToken[0]); err == nil {
									prog.Rating = r
								}
							}
						}
					default:
						prog.AddExtra(sp.Text())
					}
				})
				if prog.Title == "" || strings.HasPrefix(prog.Title, "방송 시간이 아닙니다") {
					return
				}
				rawTitle := prog.Title
				if m := daumTitleRegex.FindStringSubmatch(rawTitle); m != nil {
					parsedTitle := strings.TrimSpace(m[1])
					if parsedTitle != "" {
						prog.Title = parsedTitle
						prog.PartNum = m[2]
						prog.EpNum = m[4]
						if m[5] != "" {
							prog.SubTitle = m[5]
						} else {
							prog.SubTitle = m[3]
						}
						if prog.PartNum != "" {
							prog.Title += " " + prog.PartNum + "부"
						}
					} else {
						prog.Title = rawTitle
					}
				}
				out = append(out, prog)
			})
		})
	}
	return out, nil
}
