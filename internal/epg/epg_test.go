package epg

import (
	"testing"
	"time"
)

func TestParseTimeToDuration(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"0930", 9*time.Hour + 30*time.Minute, true},
		{"09:30", 9*time.Hour + 30*time.Minute, true},
		{"09:30:15", 9*time.Hour + 30*time.Minute + 15*time.Second, true},
		{"24:30", 24*time.Hour + 30*time.Minute, true},
		{"25150000", 25*time.Hour + 15*time.Minute, true},
		{"12:60", 0, false},
		{"", 0, false},
		{"abc", 0, false},
	}
	for _, tc := range tests {
		got, ok := ParseTimeToDuration(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("ParseTimeToDuration(%q) = (%v, %v), want (%v, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestRenderIDTemplate(t *testing.T) {
	data := IDTemplateData{
		ServiceID: "814574",
		Provider:  "NAVER",
		Name:      "KBS1",
		No:        "9",
		Category:  "지상파",
	}
	got, err := RenderIDTemplate(DefaultIDTemplate, data)
	if err != nil {
		t.Fatalf("RenderIDTemplate: %v", err)
	}
	if got != "814574.naver" {
		t.Fatalf("got %q, want %q", got, "814574.naver")
	}

	got2, err := RenderIDTemplate("{{.Provider | lower}}-{{.No}}", data)
	if err != nil {
		t.Fatalf("RenderIDTemplate custom: %v", err)
	}
	if got2 != "naver-9" {
		t.Fatalf("got %q, want %q", got2, "naver-9")
	}
}

func TestSetEndTimes(t *testing.T) {
	day := DateKST(2026, 12, 28)
	ch := &Channel{
		ID: "1.kt",
		Programs: []*Program{
			{ChannelID: "1.kt", StartTime: day.Add(10 * time.Hour), Title: "B"},
			{ChannelID: "1.kt", StartTime: day.Add(9 * time.Hour), Title: "A"},
			{ChannelID: "1.kt", StartTime: day.Add(23 * time.Hour), Title: "C"},
		},
	}
	ch.SetEndTimes()
	if ch.Programs[0].Title != "A" || !ch.Programs[0].EndTime.Equal(day.Add(10*time.Hour)) {
		t.Fatalf("unexpected prog[0]: %+v", ch.Programs[0])
	}
	if !ch.Programs[1].EndTime.Equal(day.Add(23 * time.Hour)) {
		t.Fatalf("unexpected prog[1]: %+v", ch.Programs[1])
	}
	if !ch.Programs[2].EndTime.Equal(DateKST(2026, 12, 29)) {
		t.Fatalf("unexpected prog[2] end time: %v", ch.Programs[2].EndTime)
	}
}
