package providers

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

var wavveTitleRegex = regexp.MustCompile(`^(.*?)(?:\s*[\(<]?([\d]+)회[\)>]?)?(?:\([월화수목금토일]?\))?(\([선별전주\(\)재방]*?재[\d방]?\))?\s*(?:\[(.+)\])?$`)

// WAVVE implements the Wavve live EPG provider.
type WAVVE struct{}

func (p *WAVVE) Spec() epg.ProviderSpec {
	return epg.ProviderSpec{
		Name:    "WAVVE",
		Referer: "https://www.wavve.com/",
		TPS:     3.0,
		ExtraHeaders: map[string]string{
			"wavve-credential": "none",
		},
	}
}

const wavveBaseURL = "https://apis.wavve.com"

func wavveURL(u string) string {
	u = strings.TrimSpace(u)
	if u == "" {
		return ""
	}
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return u
	}
	if strings.HasPrefix(u, "/") {
		return wavveBaseURL + u
	}
	return "https://" + u
}

func wavveBaseParams() url.Values {
	return url.Values{
		"apikey":         {"E5F3E0D30947AA5440556471321BB6D9"},
		"client_version": {"6.0.1"},
		"device":         {"pc"},
		"drm":            {"wm"},
		"partner":        {"pooq"},
		"pooqzone":       {"none"},
		"region":         {"kor"},
		"targetage":      {"all"},
	}
}

type wavveResp struct {
	List []wavveChannelItem `json:"list"`
}

type wavveChannelItem struct {
	ChannelID    string         `json:"channelid"`
	ChannelName  string         `json:"channelname"`
	ChannelImage string         `json:"channelimage"`
	List         []wavveProgram `json:"list"`
}

type wavveProgram struct {
	StartTime string     `json:"starttime"`
	EndTime   string     `json:"endtime"`
	Title     string     `json:"title"`
	TargetAge flexString `json:"targetage"`
}

func (p *WAVVE) FetchChannels(ctx context.Context, client *epg.HTTPClient, _ epg.LogFunc) ([]*epg.ChannelInfo, error) {
	now := epg.NowKST()
	todayStr := now.Format("2006-01-02")
	slot := now.Hour() / 3
	params := wavveBaseParams()
	params.Set("genre", "all")
	params.Set("limit", "500")
	params.Set("offset", "0")
	params.Set("startdatetime", fmt.Sprintf("%s %02d:00", todayStr, slot*3))
	params.Set("enddatetime", fmt.Sprintf("%s %02d:00", todayStr, (slot+1)*3))

	var resp wavveResp
	if err := client.GetJSON(ctx, wavveURL("/live/epgs"), params, &resp); err != nil {
		return nil, err
	}
	out := make([]*epg.ChannelInfo, 0, len(resp.List))
	for _, ch := range resp.List {
		out = append(out, &epg.ChannelInfo{
			Name:      epg.NormText(ch.ChannelName),
			IconURL:   wavveURL(ch.ChannelImage),
			ServiceID: epg.NormText(ch.ChannelID),
		})
	}
	return out, nil
}

func (p *WAVVE) FetchPrograms(ctx context.Context, client *epg.HTTPClient, channels []*epg.Channel, fetchDays int, logf epg.LogFunc) error {
	now := epg.NowKST()
	today := epg.TodayKST()
	channelMap := make(map[string][]wavveProgram)

	for nd := 0; nd < fetchDays; nd++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		dayStr := today.AddDate(0, 0, nd).Format("2006-01-02")
		for slot := 0; slot < 8; slot++ {
			if nd == 0 && (slot+1)*3 < now.Hour() {
				continue
			}
			params := wavveBaseParams()
			params.Set("genre", "all")
			params.Set("limit", "500")
			params.Set("offset", "0")
			params.Set("startdatetime", fmt.Sprintf("%s %02d:00", dayStr, slot*3))
			params.Set("enddatetime", fmt.Sprintf("%s %02d:00", dayStr, slot*3+3))

			var resp wavveResp
			if err := client.GetJSON(ctx, wavveURL("/live/epgs"), params, &resp); err != nil {
				logf("WARN 요청 실패 (%s slot=%d): %v", dayStr, slot, err)
				continue
			}
			for _, ch := range resp.List {
				toAppend := ch.List
				if len(toAppend) == 0 {
					continue
				}
				existing := channelMap[ch.ChannelID]
				if len(existing) > 0 {
					last := existing[len(existing)-1]
					first := toAppend[0]
					if last == first {
						toAppend = toAppend[1:]
					}
				}
				channelMap[ch.ChannelID] = append(existing, toAppend...)
			}
		}
	}

	for idx, ch := range channels {
		logf("%03d/%03d %s", idx+1, len(channels), ch)
		progs := channelMap[ch.ServiceID]
		if len(progs) == 0 {
			logf("WARN EPG 정보가 없거나 응답에서 누락된 채널입니다: %s", ch)
			continue
		}
		for _, item := range progs {
			if prog, ok := parseWavveProgram(ch.ID, item); ok {
				ch.Programs = append(ch.Programs, prog)
			}
		}
	}
	return nil
}

func parseWavveProgram(channelID string, item wavveProgram) (*epg.Program, bool) {
	stime, err := time.ParseInLocation("2006-01-02 15:04", item.StartTime, epg.KST)
	if err != nil {
		return nil, false
	}
	etime, err := time.ParseInLocation("2006-01-02 15:04", item.EndTime, epg.KST)
	if err != nil {
		return nil, false
	}
	rawTitle := html.UnescapeString(item.Title)
	prog := &epg.Program{
		ChannelID: channelID,
		StartTime: stime,
		EndTime:   etime,
		Title:     rawTitle,
	}
	if m := wavveTitleRegex.FindStringSubmatch(rawTitle); m != nil {
		parsedTitle := strings.TrimSpace(m[1])
		episode := strings.TrimSpace(strings.ReplaceAll(m[2], "회", ""))
		if parsedTitle != "" {
			prog.Title = parsedTitle
			prog.SubTitle = m[4]
		} else if trimmed := strings.TrimSpace(rawTitle); trimmed != "" {
			prog.Title = trimmed
			if episode != "" && prog.Title == episode+"회" {
				episode = ""
			}
		}
		if episode != "" && episode != "0" {
			prog.EpNum = episode
		}
		prog.Rebroadcast = m[3] != ""
	}
	age := strings.TrimSpace(item.TargetAge.String())
	if age != "" && age != "n" {
		if r, err := strconv.Atoi(age); err == nil {
			prog.Rating = r
		}
	}
	return prog, true
}
