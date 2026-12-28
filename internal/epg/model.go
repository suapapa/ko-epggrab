package epg

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ProviderOrder defines the canonical display order of supported providers.
var ProviderOrder = []string{
	"KT", "LG", "SK", "DAUM", "NAVER", "TVING", "WAVVE", "SPOTV", "KBS", "MBC", "SBS",
}

// ValidCreditTitles lists allowed XMLTV credit element names in canonical order.
var ValidCreditTitles = []string{
	"director",
	"actor",
	"writer",
	"adapter",
	"producer",
	"composer",
	"editor",
	"presenter",
	"commentator",
	"guest",
}

var validCreditOrder = func() map[string]int {
	m := make(map[string]int, len(ValidCreditTitles))
	for i, t := range ValidCreditTitles {
		m[t] = i
	}
	return m
}()

// CreditOrder returns the XMLTV ordering index for a credit title, or -1 if unsupported.
func CreditOrder(title string) int {
	if idx, ok := validCreditOrder[title]; ok {
		return idx
	}
	return -1
}

// ChannelInfo represents a channel discovered from a provider and cached in channels.json.
type ChannelInfo struct {
	Name      string `json:"name"`
	No        string `json:"no,omitempty"`
	ServiceID string `json:"service_id"`
	Category  string `json:"category,omitempty"`
	IconURL   string `json:"icon_url,omitempty"`
}

// ProviderChannels stores cached channels for one provider.
type ProviderChannels struct {
	Updated  string         `json:"updated"`
	Total    int            `json:"total"`
	Channels []*ChannelInfo `json:"channels"`
}

// ChannelDB maps uppercase provider name to its cached channel list.
type ChannelDB map[string]*ProviderChannels

// Summary returns provider count, total channel count, and latest update timestamp.
func (db ChannelDB) Summary() (providers int, total int, latestUpdated string) {
	providers = len(db)
	var latest time.Time
	for _, pc := range db {
		if pc == nil {
			continue
		}
		if pc.Total > 0 {
			total += pc.Total
		} else {
			total += len(pc.Channels)
		}
		if t, err := time.Parse(time.RFC3339Nano, pc.Updated); err == nil {
			if t.After(latest) {
				latest = t
				latestUpdated = pc.Updated
			}
		} else if pc.Updated != "" && latestUpdated == "" {
			latestUpdated = pc.Updated
		}
	}
	return providers, total, latestUpdated
}

// LoadChannelDB reads channels.json from path.
func LoadChannelDB(path string) (ChannelDB, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open channel db: %w", err)
	}
	defer f.Close()

	db := make(ChannelDB)
	if err := json.NewDecoder(f).Decode(&db); err != nil {
		return nil, fmt.Errorf("decode channel db: %w", err)
	}
	return db, nil
}

// SaveChannelDB writes channels.json atomically to path.
func SaveChannelDB(path string, db ChannelDB) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create channel db dir: %w", err)
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("create temp channel db: %w", err)
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(db); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("encode channel db: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("close temp channel db: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename channel db: %w", err)
	}
	return nil
}

// Credit represents a cast or crew member in XMLTV.
type Credit struct {
	Name  string
	Title string
	Role  string
}

// Sanitize trims whitespace from Credit fields.
func (c *Credit) Sanitize() {
	c.Name = NormText(c.Name)
	c.Title = NormText(c.Title)
	c.Role = NormText(c.Role)
}

// Program represents a single broadcast schedule entry.
type Program struct {
	ChannelID   string
	StartTime   time.Time
	EndTime     time.Time
	Title       string
	SubTitle    string
	PartNum     string
	EpNum       string
	Categories  []string
	Rebroadcast bool
	Rating      int
	Desc        string
	PosterURL   string
	Cast        []Credit
	Crew        []Credit
	Extras      []string
	Keywords    []string
}

func appendUniqueString(slice []string, val string) []string {
	v := NormText(val)
	if v == "" {
		return slice
	}
	for _, existing := range slice {
		if existing == v {
			return slice
		}
	}
	return append(slice, v)
}

// AddCategory appends a non-empty unique category.
func (p *Program) AddCategory(v string) {
	p.Categories = appendUniqueString(p.Categories, v)
}

// AddKeyword appends a non-empty unique keyword.
func (p *Program) AddKeyword(v string) {
	p.Keywords = appendUniqueString(p.Keywords, v)
}

// AddExtra appends a non-empty unique extra tag (e.g., HD, 자막).
func (p *Program) AddExtra(v string) {
	p.Extras = appendUniqueString(p.Extras, v)
}

func appendUniqueCredit(slice []Credit, c Credit) []Credit {
	c.Sanitize()
	if c.Name == "" || c.Title == "" || CreditOrder(c.Title) < 0 {
		return slice
	}
	for _, existing := range slice {
		if existing == c {
			return slice
		}
	}
	return append(slice, c)
}

// AddCast appends actor credits.
func (p *Program) AddCast(names []string) {
	for _, name := range names {
		p.Cast = appendUniqueCredit(p.Cast, Credit{Name: name, Title: "actor"})
	}
}

// AddCrew appends crew credits with the given XMLTV title (e.g., "director").
func (p *Program) AddCrew(names []string, title string) {
	for _, name := range names {
		p.Crew = appendUniqueCredit(p.Crew, Credit{Name: name, Title: title})
	}
}

// Sanitize normalizes text fields, deduplicates lists, and clamps rating.
func (p *Program) Sanitize() {
	p.Title = NormText(p.Title)
	p.SubTitle = NormText(p.SubTitle)
	p.PartNum = NormText(p.PartNum)
	p.EpNum = NormText(p.EpNum)
	p.Desc = NormText(p.Desc)
	p.PosterURL = NormText(p.PosterURL)

	if p.Title != "" && p.SubTitle == p.Title {
		p.SubTitle = ""
	}
	if p.Rating < 0 {
		p.Rating = 0
	}

	p.Categories = normStringList(p.Categories)
	p.Extras = normStringList(p.Extras)
	p.Keywords = normStringList(p.Keywords)
	p.Cast = normCredits(p.Cast)
	p.Crew = normCredits(p.Crew)
}

func normStringList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	var out []string
	for _, v := range in {
		out = appendUniqueString(out, v)
	}
	return out
}

func normCredits(in []Credit) []Credit {
	if len(in) == 0 {
		return nil
	}
	var out []Credit
	for _, c := range in {
		out = appendUniqueCredit(out, c)
	}
	return out
}

// Channel represents a resolved channel with its fetched programs.
type Channel struct {
	ID        string
	Provider  string
	ServiceID string
	Name      string
	No        string
	Category  string
	IconURL   string
	Programs  []*Program
}

func (c *Channel) String() string {
	return fmt.Sprintf("%s <%s>", c.Name, c.ID)
}

// Sanitize trims whitespace from Channel metadata.
func (c *Channel) Sanitize() {
	c.ID = NormText(c.ID)
	c.Provider = strings.ToUpper(NormText(c.Provider))
	c.ServiceID = NormText(c.ServiceID)
	c.Name = NormText(c.Name)
	c.No = NormText(c.No)
	c.Category = NormText(c.Category)
	c.IconURL = NormText(c.IconURL)
}

// SetEndTimes fills missing program EndTime values using the next program's StartTime.
// Programs are stably sorted by StartTime first, and the final program ends at next midnight KST.
func (c *Channel) SetEndTimes() {
	if len(c.Programs) == 0 {
		return
	}
	sort.SliceStable(c.Programs, func(i, j int) bool {
		return c.Programs[i].StartTime.Before(c.Programs[j].StartTime)
	})
	for i, prog := range c.Programs {
		if !prog.EndTime.IsZero() {
			continue
		}
		if i+1 < len(c.Programs) {
			prog.EndTime = c.Programs[i+1].StartTime
		} else {
			st := prog.StartTime.In(KST)
			nextDay := st.AddDate(0, 0, 1)
			prog.EndTime = DateKST(nextDay.Year(), nextDay.Month(), nextDay.Day())
		}
	}
}
