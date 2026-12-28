package providers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/suapapa/ko-epggrab/internal/epg"
)

// All returns all 11 built-in Korean EPG providers in canonical order.
func All() []epg.Provider {
	return []epg.Provider{
		&KT{},
		&LG{},
		&SK{},
		&DAUM{},
		&NAVER{},
		&TVING{},
		&WAVVE{},
		&SPOTV{},
		&KBS{},
		&MBC{},
		&SBS{},
	}
}

// flexString decodes JSON string, number, bool, or null into a Go string.
type flexString string

func (s *flexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*s = ""
		return nil
	}
	if b[0] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		*s = flexString(str)
		return nil
	}
	// Number or boolean literal
	*s = flexString(string(b))
	return nil
}

func (s flexString) String() string {
	return string(s)
}

// flexInt decodes JSON integer, numeric string, or null into an int.
type flexInt int

func (i *flexInt) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*i = 0
		return nil
	}
	var n int
	if err := json.Unmarshal(b, &n); err == nil {
		*i = flexInt(n)
		return nil
	}
	var str string
	if err := json.Unmarshal(b, &str); err == nil {
		str = strings.TrimSpace(str)
		if str == "" {
			*i = 0
			return nil
		}
		if v, err := strconv.Atoi(str); err == nil {
			*i = flexInt(v)
			return nil
		}
		*i = 0
		return nil
	}
	return fmt.Errorf("cannot decode %s as int", string(b))
}

func clampFetchDays(requested, maxDays int, provider string, logf epg.LogFunc) int {
	if requested <= 0 {
		requested = 1
	}
	if maxDays > 0 && requested > maxDays {
		if logf != nil {
			logf("WARN %s는 당일 포함 최대 %d일치만 제공합니다 (요청: %d일 -> %d일)", provider, maxDays, requested, maxDays)
		}
		return maxDays
	}
	return requested
}
