package xmltv

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

func TestWriteXMLTV(t *testing.T) {
	day := epg.DateKST(2026, 12, 28)
	ch := &epg.Channel{
		ID:        "814574.naver",
		Provider:  "NAVER",
		ServiceID: "814574",
		Name:      "KBS1",
		No:        "9",
		IconURL:   "https://example.com/kbs1.png",
		Programs: []*epg.Program{
			{
				ChannelID:   "814574.naver",
				StartTime:   day.Add(21 * time.Hour),
				EndTime:     day.Add(22 * time.Hour),
				Title:       "KBS 뉴스9 (1부)",
				SubTitle:    "특집",
				EpNum:       "12",
				Rebroadcast: true,
				Rating:      15,
				Categories:  []string{"뉴스"},
				Desc:        "테스트 설명\x00with control\x08chars & <tags>",
				PosterURL:   "https://example.com/poster.jpg",
				Cast:        []epg.Credit{{Name: "홍길동", Title: "actor"}},
				Crew:        []epg.Credit{{Name: "김감독", Title: "director"}},
			},
		},
	}

	var buf bytes.Buffer
	err := Write(&buf, []*epg.Channel{ch}, Options{
		GeneratorName:  "ko-epggrab test",
		AddEpisodeNum:  true,
		AddRebroadcast: true,
		AddDescription: true,
		AddChannelIcon: true,
		UseXMLTVNS:     true,
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	out := buf.String()
	for _, want := range []string{
		`<!DOCTYPE tv SYSTEM "xmltv.dtd">`,
		`<channel id="814574.naver">`,
		`<display-name>9 KBS1</display-name>`,
		`<icon src="https://example.com/kbs1.png" />`,
		`<programme start="20261228210000 +0900" stop="20261228220000 +0900" channel="814574.naver">`,
		`<title lang="ko">KBS 뉴스9 (12회) (재)</title>`,
		`<sub-title lang="ko">1부 특집</sub-title>`,
		`<director>김감독</director>`,
		`<actor>홍길동</actor>`,
		`<category lang="ko">뉴스</category>`,
		`<category lang="en">News / Current affairs</category>`,
		`<episode-num system="xmltv_ns">0.11.0/0</episode-num>`,
		`<previously-shown />`,
		`<value>15세 이상 관람가</value>`,
		`테스트 설명with controlchars &amp; &lt;tags&gt;`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing expected XML snippet %q\nfull output:\n%s", want, out)
		}
	}

	// Ensure generated XML is strictly well-formed.
	dec := xml.NewDecoder(strings.NewReader(out))
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("invalid XML produced: %v\n%s", err, out)
		}
	}
}
