package scheduler

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

const DefaultLogBufferLines = 1000

// LogBuffer is a concurrent ring buffer of timestamped log lines.
type LogBuffer struct {
	mu    sync.RWMutex
	lines []string
	max   int
}

func NewLogBuffer(max int) *LogBuffer {
	if max <= 0 {
		max = DefaultLogBufferLines
	}
	return &LogBuffer{max: max}
}

func (b *LogBuffer) Append(s string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.pushLineLocked(line)
	}
}

func (b *LogBuffer) Logf(format string, args ...any) {
	b.Append(fmt.Sprintf(format, args...))
}

func (b *LogBuffer) pushLineLocked(line string) {
	if line == "" {
		return
	}
	line = time.Now().Format("2006-01-02 15:04:05") + " " + line
	b.lines = append(b.lines, line)
	if len(b.lines) > b.max {
		b.lines = b.lines[len(b.lines)-b.max:]
	}
}

func (b *LogBuffer) Lines() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]string, len(b.lines))
	copy(out, b.lines)
	return out
}
