package proxy

import (
	"log"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"conslee/internal/config"
)

// Schedule types

type ScheduleMode string

const (
	ModeOnDemand     ScheduleMode = "on_demand"
	ModeScheduleOnly ScheduleMode = "schedule_only"
	ModeBoth         ScheduleMode = "both"
)

type ServiceSchedule struct {
	Mode         ScheduleMode
	Days         map[time.Weekday]bool
	StartMinutes int
	StopMinutes  int
}

func (s *ServiceSchedule) ModeString() string {
	switch s.Mode {
	case ModeScheduleOnly:
		return "schedule_only"
	case ModeBoth:
		return "both"
	default:
		return "on_demand"
	}
}

type ServiceState struct {
	// mu guards everything below. Readers (scheduler, proxy, API) take a
	// snapshot; writers (API handlers) apply changes inside update().
	mu           sync.RWMutex
	Config       config.ServiceConfig
	Target       *url.URL
	LastActivity time.Time
	Schedule     *ServiceSchedule

	// startMu serialises container starts for this service: concurrent
	// requests must not race each other (and each other's readiness waits)
	// while the containers are booting.
	startMu sync.Mutex
	// startedAt is the moment the containers were last started by Conslee.
	// Guarded by startMu.
	startedAt time.Time

	// active counts requests currently being served. Guarded by mu.
	active int
}

// ServiceSnapshot is a consistent copy of the mutable service state.
type ServiceSnapshot struct {
	Config       config.ServiceConfig
	Target       *url.URL
	Schedule     *ServiceSchedule
	LastActivity time.Time
	// Active is the number of requests being served right now.
	Active int
}

func (s *ServiceState) snapshot() ServiceSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return ServiceSnapshot{
		Config:       s.Config,
		Target:       s.Target,
		Schedule:     s.Schedule,
		LastActivity: s.LastActivity,
		Active:       s.active,
	}
}

// HasActiveRequests reports whether a request is being served right now.
func (s ServiceSnapshot) HasActiveRequests() bool {
	return s.Active > 0
}

// beginRequest / endRequest bracket a request. A service with a request in
// flight is never considered idle: WebSocket sessions (a web desktop, a
// document editor) and long downloads stay open for far longer than any idle
// timeout, and killing the container under them breaks the session.
func (s *ServiceState) beginRequest() {
	s.mu.Lock()
	s.active++
	s.mu.Unlock()
}

func (s *ServiceState) endRequest() {
	s.mu.Lock()
	if s.active > 0 {
		s.active--
	}
	s.mu.Unlock()
}

// update applies fn while holding the write lock.
func (s *ServiceState) update(fn func(*ServiceState)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

// touch records activity from a served request.
func (s *ServiceState) touch() {
	s.mu.Lock()
	s.LastActivity = time.Now()
	s.mu.Unlock()
}

// inStartupWindow reports whether the containers were started recently enough
// that the application may still be finishing its own startup (binding its
// port, restarting the listener). Requests that arrive in this window retry
// instead of returning 502.
func (s *ServiceState) inStartupWindow() bool {
	s.startMu.Lock()
	defer s.startMu.Unlock()

	if s.startedAt.IsZero() {
		return false
	}

	window := s.snapshot().Config.StartupTimeout
	if window <= 0 {
		window = 30 * time.Second
	}
	return time.Since(s.startedAt) < window
}

// DTOs

type ServiceScheduleDTO struct {
	Mode  string   `json:"mode"`
	Days  []string `json:"days,omitempty"`
	Start string   `json:"start,omitempty"`
	Stop  string   `json:"stop,omitempty"`
}

type ServiceStatusDTO struct {
	Name           string              `json:"name"`
	Host           string              `json:"host"`
	Containers     []string            `json:"containers"`
	Mode           string              `json:"mode"`
	Enabled        bool                `json:"enabled"`
	Running        bool                `json:"running"`
	LastActivity   time.Time           `json:"lastActivity"`
	IdleTimeout    string              `json:"idleTimeout"`
	StartupTimeout string              `json:"startupTimeout"`
	TargetURL      string              `json:"targetUrl"`
	HealthPath     string              `json:"healthPath"`
	SkipProxyCheck bool                `json:"skipProxyCheck"`
	Schedule       *ServiceScheduleDTO `json:"schedule,omitempty"`
}

type SystemStatusDTO struct {
	ListenAddr         string `json:"listenAddr"`
	IdleReaperInterval string `json:"idleReaperInterval"`
	// TimeZone / Now expose the clock the scheduler actually uses, so a
	// timezone mismatch (container in UTC, browser local time) is visible in
	// the UI instead of silently shifting every schedule.
	TimeZone string `json:"timeZone"`
	Now      string `json:"now"`
}

type DockerPortDTO struct {
	IP      string `json:"ip"`
	Private uint16 `json:"private"`
	Public  uint16 `json:"public"`
	Type    string `json:"type"`
}

type DockerContainerDTO struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Image  string          `json:"image"`
	State  string          `json:"state"`
	Status string          `json:"status"`
	Ports  []DockerPortDTO `json:"ports"`
	Stack  string          `json:"stack"`
}

// Schedule parsing

func parseHHMM(s string) int {
	if s == "" {
		return 0
	}
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		log.Printf("invalid time format %q, expected HH:MM", s)
		return 0
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		log.Printf("invalid time value %q, expected HH:MM", s)
		return 0
	}
	return h*60 + m
}

func ParseSchedule(sc *config.ScheduleConfig, mode string) *ServiceSchedule {
	if sc == nil {
		return nil
	}
	m := ServiceSchedule{
		Mode: ModeOnDemand,
		Days: map[time.Weekday]bool{},
	}

	switch mode {
	case "schedule_only":
		m.Mode = ModeScheduleOnly
	case "both":
		m.Mode = ModeBoth
	default:
		m.Mode = ModeOnDemand
	}

	for _, d := range sc.Days {
		switch strings.ToLower(d) {
		case "mon":
			m.Days[time.Monday] = true
		case "tue":
			m.Days[time.Tuesday] = true
		case "wed":
			m.Days[time.Wednesday] = true
		case "thu":
			m.Days[time.Thursday] = true
		case "fri":
			m.Days[time.Friday] = true
		case "sat":
			m.Days[time.Saturday] = true
		case "sun":
			m.Days[time.Sunday] = true
		}
	}

	m.StartMinutes = parseHHMM(sc.Start)
	m.StopMinutes = parseHHMM(sc.Stop)

	return &m
}

func (s ServiceSnapshot) ShouldBeUp(now time.Time) bool {
	if s.Schedule == nil {
		return false
	}
	sch := s.Schedule

	if len(sch.Days) > 0 && !sch.Days[now.Weekday()] {
		return false
	}

	mins := now.Hour()*60 + now.Minute()

	if sch.StartMinutes == sch.StopMinutes {
		return true
	}
	if sch.StartMinutes < sch.StopMinutes {
		return mins >= sch.StartMinutes && mins < sch.StopMinutes
	}
	return mins >= sch.StartMinutes || mins < sch.StopMinutes
}

// ShouldBeUp is a convenience wrapper that reads a consistent snapshot.
func (s *ServiceState) ShouldBeUp(now time.Time) bool {
	return s.snapshot().ShouldBeUp(now)
}
