package main

import (
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

const (
	defaultRuntimeLogCapacity = 4000
	defaultRuntimeLogTail     = 100
	maxRuntimeLogTail         = 500
)

var ansiEscapePattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

type runtimeLogRecord struct {
	CapturedAt time.Time
	Source     string
	Message    string
}

type RuntimeLogStore struct {
	mu       sync.RWMutex
	capacity int
	records  []runtimeLogRecord
}

type runtimeLogWriter struct {
	store   *RuntimeLogStore
	source  string
	mu      sync.Mutex
	pending string
}

func NewRuntimeLogStore(capacity int) *RuntimeLogStore {
	if capacity <= 0 {
		capacity = defaultRuntimeLogCapacity
	}

	return &RuntimeLogStore{
		capacity: capacity,
		records:  make([]runtimeLogRecord, 0, capacity),
	}
}

func InitRuntimeLogging() *RuntimeLogStore {
	store := NewRuntimeLogStore(defaultRuntimeLogCapacity)

	logrus.SetFormatter(&logrus.TextFormatter{
		FullTimestamp: true,
		DisableColors: true,
	})
	logrus.SetOutput(io.MultiWriter(os.Stderr, store.Writer("logrus")))

	slogHandler := slog.NewTextHandler(
		io.MultiWriter(os.Stderr, store.Writer("slog")),
		&slog.HandlerOptions{Level: slog.LevelInfo},
	)
	slog.SetDefault(slog.New(slogHandler))

	return store
}

func (s *RuntimeLogStore) Writer(source string) io.Writer {
	return &runtimeLogWriter{
		store:  s,
		source: source,
	}
}

func (w *runtimeLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.pending += string(p)
	lines := strings.Split(w.pending, "\n")
	w.pending = lines[len(lines)-1]

	for _, line := range lines[:len(lines)-1] {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		w.store.append(w.source, line)
	}

	return len(p), nil
}

func (s *RuntimeLogStore) append(source, message string) {
	clean := sanitizeRuntimeLogLine(message)
	if clean == "" {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.records) == s.capacity {
		copy(s.records, s.records[1:])
		s.records[len(s.records)-1] = runtimeLogRecord{
			CapturedAt: time.Now(),
			Source:     source,
			Message:    clean,
		}
		return
	}

	s.records = append(s.records, runtimeLogRecord{
		CapturedAt: time.Now(),
		Source:     source,
		Message:    clean,
	})
}

func sanitizeRuntimeLogLine(line string) string {
	line = ansiEscapePattern.ReplaceAllString(line, "")
	line = strings.TrimSpace(line)
	return line
}

func normalizeRuntimeLogQuery(query RuntimeLogQuery) RuntimeLogQuery {
	query.Contains = strings.TrimSpace(query.Contains)

	switch {
	case query.Tail <= 0:
		query.Tail = defaultRuntimeLogTail
	case query.Tail > maxRuntimeLogTail:
		query.Tail = maxRuntimeLogTail
	}

	if query.SinceSeconds < 0 {
		query.SinceSeconds = 0
	}

	return query
}

func (s *RuntimeLogStore) Query(query RuntimeLogQuery) *RuntimeLogsResult {
	query = normalizeRuntimeLogQuery(query)

	cutoff := time.Time{}
	if query.SinceSeconds > 0 {
		cutoff = time.Now().Add(-time.Duration(query.SinceSeconds) * time.Second)
	}

	needle := strings.ToLower(query.Contains)

	s.mu.RLock()
	defer s.mu.RUnlock()

	matched := make([]RuntimeLogEntry, 0, query.Tail)
	for _, record := range s.records {
		if !cutoff.IsZero() && record.CapturedAt.Before(cutoff) {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(record.Message), needle) {
			continue
		}

		matched = append(matched, RuntimeLogEntry{
			CapturedAt: record.CapturedAt.Format(time.RFC3339),
			Source:     record.Source,
			Message:    record.Message,
		})
	}

	totalMatched := len(matched)
	if totalMatched > query.Tail {
		matched = matched[totalMatched-query.Tail:]
	}

	result := &RuntimeLogsResult{
		Scope:        "进程内运行日志缓冲，仅包含当前 xiaohongshu-mcp 容器启动后的日志。",
		Tail:         query.Tail,
		Contains:     query.Contains,
		SinceSeconds: query.SinceSeconds,
		Matched:      totalMatched,
		Returned:     len(matched),
		Truncated:    totalMatched > len(matched),
		Entries:      matched,
	}

	if !cutoff.IsZero() {
		result.Since = cutoff.Format(time.RFC3339)
	}

	return result
}

func (s *AppServer) runtimeLogsPayload(query RuntimeLogQuery) *RuntimeLogsResult {
	if s.runtimeLogs == nil {
		return &RuntimeLogsResult{
			Scope:    "运行日志缓冲未初始化。",
			Tail:     defaultRuntimeLogTail,
			Returned: 0,
			Entries:  []RuntimeLogEntry{},
		}
	}

	return s.runtimeLogs.Query(query)
}
