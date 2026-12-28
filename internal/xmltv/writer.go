package xmltv

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

const xmltvTimeFormat = "20060102150405 +0900"

var (
	ptnTitlePart = regexp.MustCompile(`^(.*) \(?(\d+부)\)?$`)
	ptnSpaces    = regexp.MustCompile(` {2,}`)
)

// catKo2En maps common Korean genre names to standard English XMLTV categories.
var catKo2En = map[string]string{
	"교양":    "Arts / Culture (without music)",
	"만화":    "Cartoons / Puppets",
	"교육":    "Education / Science / Factual topics",
	"취미":    "Leisure hobbies",
	"드라마":   "Movie / Drama",
	"영화":    "Movie / Drama",
	"음악":    "Music / Ballet / Dance",
	"뉴스":    "News / Current affairs",
	"다큐":    "Documentary",
	"라이프":   "Documentary",
	"시사/다큐": "Documentary",
	"연예":    "Show / Game show",
	"스포츠":   "Sports",
	"홈쇼핑":   "Advertisement / Shopping",
}

// Options controls XMLTV formatting details.
type Options struct {
	GeneratorName  string
	AddEpisodeNum  bool
	AddRebroadcast bool
	AddDescription bool
	AddChannelIcon bool
	UseXMLTVNS     bool
	Logf           epg.LogFunc
}

// WriteFileAtomic writes the XMLTV document atomically to path.
func WriteFileAtomic(path string, channels []*epg.Channel, opts Options) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create xmltv dir: %w", err)
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("create temp xmltv file: %w", err)
	}
	bw := bufio.NewWriterSize(f, 64*1024)
	if err := Write(bw, channels, opts); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := bw.Flush(); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("flush xmltv: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("close xmltv: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename xmltv: %w", err)
	}
	return nil
}

// Write serializes channels and their programs as an XMLTV 1.0 document.
func Write(w io.Writer, channels []*epg.Channel, opts Options) error {
	gen := opts.GeneratorName
	if gen == "" {
		gen = "ko-epggrab"
	}

	if _, err := io.WriteString(w, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"); err != nil {
		return err
	}
	if _, err := io.WriteString(w, "<!DOCTYPE tv SYSTEM \"xmltv.dtd\">\n\n"); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "<tv generator-info-name=\"%s\">\n", escapeAttr(gen)); err != nil {
		return err
	}

	for _, ch := range channels {
		if ch == nil {
			continue
		}
		ch.Sanitize()
		if len(ch.Programs) == 0 {
			if opts.Logf != nil {
				opts.Logf("WARN 프로그램이 없어 채널 제외: %s", ch.ID)
			}
			continue
		}
		if err := writeChannel(w, ch, opts.AddChannelIcon); err != nil {
			return err
		}
	}

	for _, ch := range channels {
		if ch == nil || len(ch.Programs) == 0 {
			continue
		}
		for _, prog := range ch.Programs {
			if prog == nil {
				continue
			}
			if err := writeProgram(w, prog, opts); err != nil {
				return err
			}
		}
	}

	_, err := io.WriteString(w, "</tv>\n")
	return err
}

func writeChannel(w io.Writer, ch *epg.Channel, addIcon bool) error {
	var b strings.Builder
	fmt.Fprintf(&b, "  <channel id=\"%s\">\n", escapeAttr(ch.ID))
	writeTextElem(&b, "    ", "display-name", ch.Name, nil)
	writeTextElem(&b, "    ", "display-name", ch.Provider, nil)
	if ch.No != "" {
		writeTextElem(&b, "    ", "display-name", ch.No, nil)
		writeTextElem(&b, "    ", "display-name", ch.No+" "+ch.Name, nil)
		writeTextElem(&b, "    ", "display-name", ch.No+" "+ch.Provider, nil)
	}
	if addIcon && ch.IconURL != "" {
		writeEmptyElem(&b, "    ", "icon", [][2]string{{"src", ch.IconURL}})
	}
	b.WriteString("  </channel>\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func writeProgram(w io.Writer, p *epg.Program, opts Options) error {
	p.Sanitize()
	if p.ChannelID == "" || p.StartTime.IsZero() || p.EndTime.IsZero() {
		return nil
	}
	if p.EndTime.Before(p.StartTime) {
		return nil
	}

	stime := p.StartTime.In(epg.KST).Format(xmltvTimeFormat)
	etime := p.EndTime.In(epg.KST).Format(xmltvTimeFormat)

	title := p.Title
	subTitle := p.SubTitle
	if title != "" {
		if m := ptnTitlePart.FindStringSubmatch(title); m != nil {
			title = strings.TrimSpace(m[1])
			subTitle = joinNonEmpty(" ", m[2], subTitle)
		}
	}

	baseTitle := title
	if baseTitle == "" {
		baseTitle = subTitle
	}
	if baseTitle == "" {
		baseTitle = "제목 없음"
	}

	rebroadcastLabel := ""
	if p.Rebroadcast {
		rebroadcastLabel = "재"
	}

	var titleParts []string
	titleParts = append(titleParts, baseTitle)
	if p.EpNum != "" && opts.AddEpisodeNum {
		titleParts = append(titleParts, fmt.Sprintf("(%s회)", p.EpNum))
	}
	if rebroadcastLabel != "" && opts.AddRebroadcast {
		titleParts = append(titleParts, fmt.Sprintf("(%s)", rebroadcastLabel))
	}
	finalTitle := ptnSpaces.ReplaceAllString(strings.Join(titleParts, " "), " ")

	ratingStr := "전체 관람가"
	if p.Rating > 0 {
		ratingStr = fmt.Sprintf("%d세 이상 관람가", p.Rating)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "  <programme start=\"%s\" stop=\"%s\" channel=\"%s\">\n",
		escapeAttr(stime), escapeAttr(etime), escapeAttr(p.ChannelID))

	writeTextElem(&b, "    ", "title", finalTitle, [][2]string{{"lang", "ko"}})
	if subTitle != "" {
		writeTextElem(&b, "    ", "sub-title", subTitle, [][2]string{{"lang", "ko"}})
	}

	if opts.AddDescription {
		var descLines []string
		descLines = append(descLines, finalTitle)
		if subTitle != "" {
			descLines = append(descLines, "부제 : "+subTitle)
		}
		if rebroadcastLabel != "" {
			descLines = append(descLines, "방송 : "+rebroadcastLabel+"방송")
		}
		if p.EpNum != "" {
			descLines = append(descLines, fmt.Sprintf("회차 : %s회", p.EpNum))
		}
		if len(p.Categories) > 0 {
			descLines = append(descLines, "장르 : "+strings.Join(p.Categories, ","))
		}
		if len(p.Cast) > 0 {
			names := make([]string, 0, len(p.Cast))
			for _, c := range p.Cast {
				names = append(names, c.Name)
			}
			descLines = append(descLines, "출연 : "+strings.Join(names, ","))
		}
		if len(p.Crew) > 0 {
			names := make([]string, 0, len(p.Crew))
			for _, c := range p.Crew {
				names = append(names, c.Name)
			}
			descLines = append(descLines, "제작 : "+strings.Join(names, ","))
		}
		descLines = append(descLines, "등급 : "+ratingStr)
		if p.Desc != "" {
			descLines = append(descLines, p.Desc)
		}
		desc := ptnSpaces.ReplaceAllString(strings.Join(descLines, "\n"), " ")
		writeTextElem(&b, "    ", "desc", desc, [][2]string{{"lang", "ko"}})
	}

	if len(p.Cast) > 0 || len(p.Crew) > 0 {
		combined := make([]epg.Credit, 0, len(p.Cast)+len(p.Crew))
		combined = append(combined, p.Cast...)
		combined = append(combined, p.Crew...)
		sort.SliceStable(combined, func(i, j int) bool {
			return epg.CreditOrder(combined[i].Title) < epg.CreditOrder(combined[j].Title)
		})
		b.WriteString("    <credits>\n")
		for _, cc := range combined {
			var attrs [][2]string
			if cc.Role != "" {
				attrs = append(attrs, [2]string{"role", cc.Role})
			}
			writeTextElem(&b, "      ", cc.Title, cc.Name, attrs)
		}
		b.WriteString("    </credits>\n")
	}

	for _, catKo := range p.Categories {
		writeTextElem(&b, "    ", "category", catKo, [][2]string{{"lang", "ko"}})
		if catEn, ok := catKo2En[catKo]; ok {
			writeTextElem(&b, "    ", "category", catEn, [][2]string{{"lang", "en"}})
		}
	}

	for _, kw := range p.Keywords {
		writeTextElem(&b, "    ", "keyword", kw, [][2]string{{"lang", "ko"}})
	}

	if p.PosterURL != "" {
		writeEmptyElem(&b, "    ", "icon", [][2]string{{"src", p.PosterURL}})
	}

	if p.EpNum != "" {
		if opts.UseXMLTVNS {
			if epNS, ok := formatXMLTVNS(p.EpNum); ok {
				writeTextElem(&b, "    ", "episode-num", epNS, [][2]string{{"system", "xmltv_ns"}})
			} else {
				writeTextElem(&b, "    ", "episode-num", p.EpNum, [][2]string{{"system", "onscreen"}})
			}
		} else {
			writeTextElem(&b, "    ", "episode-num", p.EpNum, [][2]string{{"system", "onscreen"}})
		}
	}

	if p.Rebroadcast {
		writeEmptyElem(&b, "    ", "previously-shown", nil)
	}

	b.WriteString("    <rating system=\"KR\">\n")
	writeTextElem(&b, "      ", "value", ratingStr, nil)
	b.WriteString("    </rating>\n")

	b.WriteString("  </programme>\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func formatXMLTVNS(ep string) (string, bool) {
	first := strings.SplitN(ep, ",", 2)[0]
	n, err := strconv.Atoi(strings.TrimSpace(first))
	if err != nil {
		return "", false
	}
	return fmt.Sprintf("0.%d.0/0", n-1), true
}

func joinNonEmpty(sep string, parts ...string) string {
	var out []string
	for _, s := range parts {
		if v := strings.TrimSpace(s); v != "" {
			out = append(out, v)
		}
	}
	return strings.Join(out, sep)
}

func writeTextElem(b *strings.Builder, indent, tag, text string, attrs [][2]string) {
	b.WriteString(indent)
	b.WriteByte('<')
	b.WriteString(tag)
	for _, a := range attrs {
		fmt.Fprintf(b, " %s=\"%s\"", a[0], escapeAttr(a[1]))
	}
	b.WriteByte('>')
	b.WriteString(escapeText(text))
	b.WriteString("</")
	b.WriteString(tag)
	b.WriteString(">\n")
}

func writeEmptyElem(b *strings.Builder, indent, tag string, attrs [][2]string) {
	b.WriteString(indent)
	b.WriteByte('<')
	b.WriteString(tag)
	for _, a := range attrs {
		fmt.Fprintf(b, " %s=\"%s\"", a[0], escapeAttr(a[1]))
	}
	b.WriteString(" />\n")
}

// StripIllegalXMLChars removes characters disallowed in XML 1.0 documents.
func StripIllegalXMLChars(s string) string {
	return strings.Map(func(r rune) rune {
		if isValidXMLRune(r) {
			return r
		}
		return -1
	}, s)
}

func isValidXMLRune(r rune) bool {
	if r == 0x09 || r == 0x0A || r == 0x0D {
		return true
	}
	if r >= 0x20 && r <= 0xD7FF {
		if (r >= 0x7F && r <= 0x84) || (r >= 0x86 && r <= 0x9F) {
			return false
		}
		return true
	}
	if r >= 0xE000 && r <= 0xFFFD {
		if r >= 0xFDD0 && r <= 0xFDDF {
			return false
		}
		return true
	}
	if r >= 0x10000 && r <= 0x10FFFF {
		low := r & 0xFFFF
		if low == 0xFFFE || low == 0xFFFF {
			return false
		}
		return true
	}
	return false
}

func escapeText(s string) string {
	clean := StripIllegalXMLChars(s)
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(clean))
	return buf.String()
}

func escapeAttr(s string) string {
	return escapeText(s)
}
