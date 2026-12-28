package main

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type sessionState struct {
	sessionInfo
	*processInfo
}
type processInfo struct {
	PID           int      `json:"pid"`
	CPUPercent    *float64 `json:"cpuPercent"`
	MemoryMB      *float64 `json:"memoryMB"`
	UptimeSeconds int64    `json:"uptimeSeconds"`
	Connected     bool     `json:"connected"`
}
type sample struct {
	at                  time.Time
	start, ticks, pages uint64
}
type processStats struct {
	pid     int
	started time.Time
	last    sample
	cpu     *float64
}

func parseStat(line string, now time.Time) sample {
	// Linux /proc/PID/stat: comm can have spaces or closing parentheses.
	end := strings.LastIndexByte(line, ')')
	if end < 0 {
		return sample{}
	}
	fields := strings.Fields(line[end+1:])
	if len(fields) < 22 || fields[0] == "Z" || fields[0] == "X" {
		return sample{}
	}
	user, e := strconv.ParseUint(fields[11], 10, 64)
	sys, f := strconv.ParseUint(fields[12], 10, 64)
	start, g := strconv.ParseUint(fields[19], 10, 64)
	pages, h := strconv.ParseUint(fields[21], 10, 64)
	if e != nil || f != nil || g != nil || h != nil || user+sys < user {
		return sample{}
	}
	return sample{at: now, start: start, ticks: user + sys, pages: pages}
}
func readStat(pid int) sample {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return sample{}
	}
	return parseStat(string(data), time.Now())
}
func monitorProcess(pid int) processStats {
	return processStats{pid: pid, started: time.Now(), last: readStat(pid)}
}
func (m *processStats) measure(next sample, v *processInfo) {
	if next.at.IsZero() || m.last.at.IsZero() || next.start != m.last.start || next.ticks < m.last.ticks {
		return
	}
	mb := float64(next.pages) * float64(os.Getpagesize()) / (1 << 20)
	v.MemoryMB = &mb
	// Linux x86_64 exports process CPU time as USER_HZ=100.
	if elapsed := next.at.Sub(m.last.at); elapsed >= 250*time.Millisecond {
		cpu := float64(next.ticks-m.last.ticks) / elapsed.Seconds()
		m.cpu = &cpu
		m.last = next
	}
	v.CPUPercent = m.cpu
}
func (s *session) state() sessionState {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := sessionState{sessionInfo: s.info}
	if !state.Active {
		return state
	}
	m := &s.stats
	state.processInfo = &processInfo{PID: m.pid, UptimeSeconds: int64(time.Since(m.started) / time.Second), Connected: s.peer != nil}
	m.measure(readStat(m.pid), state.processInfo)
	return state
}
