package providers

import (
	"testing"
	"time"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

func TestParseSKDay(t *testing.T) {
	items := []skScheduleItem{
		{
			EventDt:      "20261228",
			NMTitle:      "테스트 드라마(12회)<특별편>(재)",
			CDRating:     "15",
			DtEventStart: "20261228210000",
			DtEventEnd:   "20261228220000",
			CDGenre:      "1",
			NMSynop:      "시놉시스",
		},
		{
			EventDt:      "20261229",
			NMTitle:      "다음날",
			DtEventStart: "20261229010000",
			DtEventEnd:   "20261229020000",
		},
	}
	progs := parseSKDay("1.sk", items, "20261228")
	if len(progs) != 1 {
		t.Fatalf("len = %d, want 1", len(progs))
	}
	p := progs[0]
	if p.Title != "테스트 드라마" || p.EpNum != "12" || p.SubTitle != "특별편" || !p.Rebroadcast || p.Rating != 15 {
		t.Fatalf("unexpected program: %+v", p)
	}
	if len(p.Categories) != 1 || p.Categories[0] != "드라마" {
		t.Fatalf("unexpected categories: %+v", p.Categories)
	}
}

func TestParseLGDay(t *testing.T) {
	items := []lgScheduleItem{
		{
			Title:    "[HD]예능쇼[겨울특집] (5회) <재>",
			Desc:     "재미있는 쇼",
			BrdDt:    "20261228",
			StrtTme:  "19:30:00",
			AgeGrdCd: "2",
			RsolNm:   "HD",
			SubtYn:   "Y",
			GnreCd:   "08",
		},
	}
	progs := parseLGDay("1.lg", items)
	if len(progs) != 1 {
		t.Fatalf("len = %d, want 1", len(progs))
	}
	p := progs[0]
	if p.Title != "예능쇼" || p.SubTitle != "겨울특집" || p.EpNum != "5" || !p.Rebroadcast || p.Rating != 12 {
		t.Fatalf("unexpected program: %+v", p)
	}
}

func TestParseSPOTVChannel(t *testing.T) {
	items := []spotvProgram{
		{
			ChannelID: "10",
			Title:     "[PL] 아스널 vs 첼시 (24라운드)",
			StartTime: "2026-12-28 21:00",
			EndTime:   "2026-12-28 23:00",
			Type:      300,
		},
	}
	progs := parseSPOTVChannel("10.spotv", items)
	if len(progs) != 1 {
		t.Fatalf("len = %d, want 1", len(progs))
	}
	p := progs[0]
	if p.Title != "아스널 vs 첼시" || p.SubTitle != "PL, 24라운드" || !p.Rebroadcast {
		t.Fatalf("unexpected program: %+v", p)
	}
}

func TestParseSBSDay(t *testing.T) {
	day := epg.DateKST(2026, 12, 28)
	items := []sbsScheduleItem{
		{
			Title:     "SBS 8 뉴스",
			TargetAge: 0,
			StartTime: "20:00",
			EndTime:   "21:00",
		},
		{
			Title:     "심야 영화",
			TargetAge: 15,
			StartTime: "23:30",
			EndTime:   "01:00",
		},
	}
	progs := parseSBSDay("S01.sbs", day, items)
	if len(progs) != 2 {
		t.Fatalf("len = %d, want 2", len(progs))
	}
	if !progs[1].EndTime.Equal(epg.DateKST(2026, 12, 29).Add(time.Hour)) {
		t.Fatalf("midnight wrap failed: %v", progs[1].EndTime)
	}
}

func TestParseTVINGChannel(t *testing.T) {
	scheds := []tvingSchedule{
		{
			BroadcastStartTime: "20261228200000",
			BroadcastEndTime:   "20261228213000",
			RerunYN:            "Y",
			Program: &tvingMedia{
				GradeCode:     "CPTG0400",
				Name:          tvingLangText{Ko: "눈물의 여왕", En: "Queen of Tears"},
				Category1Name: &tvingLangText{Ko: "드라마"},
				Actor:         []string{"김수현", "김지원"},
				Director:      []string{"장영우"},
				Image:         []tvingImage{{Code: "CAIP0900", URL: "/poster.jpg"}},
				Synopsis:      tvingLangText{Ko: "기본 줄거리"},
			},
			Episode: &struct {
				Frequency flexInt        `json:"frequency"`
				Synopsis  *tvingLangText `json:"synopsis"`
			}{
				Frequency: 8,
				Synopsis:  &tvingLangText{Ko: "8화 줄거리"},
			},
		},
	}
	progs := parseTVINGChannel("C00551.tving", scheds)
	if len(progs) != 1 {
		t.Fatalf("len = %d, want 1", len(progs))
	}
	p := progs[0]
	if p.Title != "눈물의 여왕" || p.EpNum != "8" || p.Desc != "8화 줄거리" || p.Rating != 15 || !p.Rebroadcast {
		t.Fatalf("unexpected program: %+v", p)
	}
	if p.PosterURL != "https://image.tving.com/poster.jpg" {
		t.Fatalf("poster = %q", p.PosterURL)
	}
}

func TestParseWavveProgram(t *testing.T) {
	p, ok := parseWavveProgram("K01.wavve", wavveProgram{
		StartTime: "2026-12-28 21:00",
		EndTime:   "2026-12-28 22:00",
		Title:     "나 혼자 산다(500회)(재)[특집]",
		TargetAge: "15",
	})
	if !ok {
		t.Fatalf("expected ok")
	}
	if p.Title != "나 혼자 산다" || p.EpNum != "500" || !p.Rebroadcast || p.SubTitle != "특집" || p.Rating != 15 {
		t.Fatalf("unexpected program: %+v", p)
	}
}

func TestParseKBSChannelsAndProgram(t *testing.T) {
	sampleHTML := `<script>window.adminChannelList = JSON.parse('{\"channel\":[{\"channel_group_name\":\"TV\",\"channel_master\":[{\"title\":\"KBS 1TV\",\"channel_code\":\"11\",\"image_path_channel_logo\":\"https:\/\/img.kbs.co.kr\/11.png\"}]}]}');</script>`
	chs, err := parseKBSChannelsHTML(sampleHTML)
	if err != nil || len(chs) != 1 || chs[0].ServiceID != "11" || chs[0].Category != "TV" {
		t.Fatalf("parseKBSChannelsHTML: chs=%+v err=%v", chs, err)
	}

	progs := parseKBSChannel("11.kbs", []kbsScheduleItem{
		{
			ScheduleUniqueID:      "u1",
			ProgramPlannedDate:    "20261228",
			ProgramPlannedStart:   "233000",
			ProgramPlannedEnd:     "003000",
			ProgramTitle:          "KBS 스페셜",
			ProgramSequenceNumber: "3",
			DeliberationGrade:     "12세 이상",
			RerunClassification:   "재방",
			ProgramActor:          "배우A, 배우B",
			ProgramStaff:          "PD김",
		},
	})
	if len(progs) != 1 || progs[0].Rating != 12 || !progs[0].Rebroadcast || len(progs[0].Cast) != 2 {
		t.Fatalf("unexpected kbs program: %+v", progs)
	}
}

func TestParseMBCDayWrap(t *testing.T) {
	items := []mbcScheduleItem{
		{ProgramTitle: "늦은 프로", StartTime: "23:30", EndTime: "24:30", TargetAge: "15"},
		{ProgramTitle: "새벽 프로", StartTime: "00:30", EndTime: "01:30", TargetAge: "0"},
	}
	progs := parseMBCDay("P_1.mbc", "mbcplus", "20261228", items)
	if len(progs) != 2 {
		t.Fatalf("len = %d, want 2", len(progs))
	}
	if !progs[1].StartTime.Equal(epg.DateKST(2026, 12, 29).Add(30 * time.Minute)) {
		t.Fatalf("expected post-midnight roll to next day, got %v", progs[1].StartTime)
	}
}

func TestParseNaverHTML(t *testing.T) {
	chHTML := `<ul><li class="item"><div><div data-cid="814574"></div><div class="channel_name"><a>KBS1</a></div></div></li></ul>`
	chs, err := parseNaverChannelsHTML(chHTML, "지상파")
	if err != nil || len(chs) != 1 || chs[0].ServiceID != "814574" || chs[0].Name != "KBS1" {
		t.Fatalf("parseNaverChannelsHTML: %+v err=%v", chs, err)
	}

	dayHTML := `<ul><li class="list"><div></div><div>21:00</div><div></div><div><span class="ico_age">15세</span><span class="re">재</span></div><div>뉴스 &amp; 특집</div><div>부제</div></li></ul>`
	progs, err := parseNaverDayHTML("814574.naver", dayHTML, epg.DateKST(2026, 12, 28))
	if err != nil || len(progs) != 1 {
		t.Fatalf("parseNaverDayHTML: %+v err=%v", progs, err)
	}
	if progs[0].Title != "뉴스 & 특집" || progs[0].SubTitle != "부제" || progs[0].Rating != 15 || !progs[0].Rebroadcast {
		t.Fatalf("unexpected naver program: %+v", progs[0])
	}
}

func TestParseKTHTML(t *testing.T) {
	chHTML := `<ul><li><a href="#"><span class="ch">9 KBS 1TV</span></a></li></ul>`
	chs, err := parseKTChannelsHTML(chHTML, "지상파")
	if err != nil || len(chs) != 1 || chs[0].ServiceID != "9" || chs[0].Name != "KBS 1TV" {
		t.Fatalf("parseKTChannelsHTML: %+v err=%v", chs, err)
	}

	schedHTML := `<table><tbody><tr><td>21</td><td><p>00</p></td><td><p>방송중 드라마 1부<img alt="15세 이상 시청 가능"/></p></td><td><p>드라마</p></td></tr></tbody></table>`
	progs, err := parseKTDayHTML("9.kt", schedHTML, epg.DateKST(2026, 12, 28))
	if err != nil || len(progs) != 1 {
		t.Fatalf("parseKTDayHTML: %+v err=%v", progs, err)
	}
	if progs[0].Title != "드라마 (1부)" || progs[0].Rating != 15 {
		t.Fatalf("unexpected kt program: %+v", progs[0])
	}
}

func TestParseDaumHTML(t *testing.T) {
	chHTML := `<div disp-attr="B3T"><div id="channelNaviLayer"><div class="layer_tv layer_all"><ul><li>KBS1</li></ul></div></div></div>`
	chs, err := parseDaumChannelsHTML(chHTML, "지상파")
	if err != nil || len(chs) != 1 || chs[0].ServiceID != "지상파 KBS1" {
		t.Fatalf("parseDaumChannelsHTML: %+v err=%v", chs, err)
	}

	var rows string
	for h := 0; h < 24; h++ {
		if h == 21 {
			rows += `<tr><td><dl><dt>00</dt><dd><a>드라마 12회 &lt;부제&gt;</a><span class="ico_re">재</span><span class="ico_rate15">15</span></dd></dl></td></tr>`
		} else {
			rows += `<tr><td></td></tr>`
		}
	}
	schedHTML := `<div disp-attr="B3T"><div class="tbl_head head_type2"><span><span class="date">12.28</span></span></div><div id="tvProgramListWrap"><table><tbody>` + rows + `</tbody></table></div></div>`
	progs, err := parseDaumScheduleHTML("kbs1.daum", schedHTML, epg.DateKST(2026, 12, 28).Add(12*time.Hour))
	if err != nil || len(progs) != 1 {
		t.Fatalf("parseDaumScheduleHTML: %+v err=%v", progs, err)
	}
	p := progs[0]
	if p.Title != "드라마" || p.EpNum != "12" || p.SubTitle != "부제" || !p.Rebroadcast || p.Rating != 15 {
		t.Fatalf("unexpected daum program: %+v", p)
	}
}
