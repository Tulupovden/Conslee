package proxy

import (
	"testing"
	"time"

	"conslee/internal/config"
)

func scheduleFor(t *testing.T, mode string, days []string, start, stop string) *ServiceSchedule {
	t.Helper()
	return ParseSchedule(&config.ScheduleConfig{Days: days, Start: start, Stop: stop}, mode)
}

func at(weekday time.Weekday, hour, min int) time.Time {
	// Any date works; use a Monday-based anchor and step to the wanted weekday.
	base := time.Date(2026, time.November, 30, hour, min, 0, 0, time.Local) // Monday
	delta := int(weekday) - int(time.Monday)
	if delta < 0 {
		delta += 7
	}
	return base.AddDate(0, 0, delta)
}

func TestShouldBeUpInsideWindow(t *testing.T) {
	s := scheduleFor(t, "schedule_only", nil, "09:00", "18:00")
	svc := &ServiceState{Schedule: s}

	if !svc.ShouldBeUp(at(time.Tuesday, 9, 0)) {
		t.Error("expected up at 09:00")
	}
	if !svc.ShouldBeUp(at(time.Tuesday, 17, 59)) {
		t.Error("expected up at 17:59")
	}
	if svc.ShouldBeUp(at(time.Tuesday, 18, 0)) {
		t.Error("expected down at 18:00")
	}
	if svc.ShouldBeUp(at(time.Tuesday, 8, 59)) {
		t.Error("expected down at 08:59")
	}
}

func TestShouldBeUpAcrossMidnight(t *testing.T) {
	s := scheduleFor(t, "both", nil, "22:00", "06:00")
	svc := &ServiceState{Schedule: s}

	if !svc.ShouldBeUp(at(time.Friday, 23, 30)) {
		t.Error("expected up at 23:30")
	}
	if !svc.ShouldBeUp(at(time.Friday, 5, 0)) {
		t.Error("expected up at 05:00")
	}
	if svc.ShouldBeUp(at(time.Friday, 12, 0)) {
		t.Error("expected down at 12:00")
	}
}

func TestShouldBeUpRespectsDays(t *testing.T) {
	s := scheduleFor(t, "schedule_only", []string{"mon", "wed"}, "08:00", "20:00")
	svc := &ServiceState{Schedule: s}

	if !svc.ShouldBeUp(at(time.Monday, 12, 0)) {
		t.Error("expected up on Monday")
	}
	if svc.ShouldBeUp(at(time.Tuesday, 12, 0)) {
		t.Error("expected down on Tuesday")
	}
}

func TestShouldBeUpEqualStartStopMeansAllDay(t *testing.T) {
	s := scheduleFor(t, "schedule_only", nil, "10:00", "10:00")
	svc := &ServiceState{Schedule: s}

	for _, hour := range []int{0, 6, 10, 15, 23} {
		if !svc.ShouldBeUp(at(time.Sunday, hour, 0)) {
			t.Errorf("expected up at %02d:00 with equal start/stop", hour)
		}
	}
}

func TestShouldBeUpWithoutSchedule(t *testing.T) {
	svc := &ServiceState{}
	if svc.ShouldBeUp(time.Now()) {
		t.Error("service without schedule must never be considered up by schedule")
	}
}

func TestParseScheduleInvalidTimeFallsBackToMidnight(t *testing.T) {
	s := scheduleFor(t, "on_demand", nil, "29:99", "18:00")
	if s.StartMinutes != 0 {
		t.Errorf("expected invalid start to fall back to 0, got %d", s.StartMinutes)
	}
	if s.StopMinutes != 18*60 {
		t.Errorf("expected stop 1080, got %d", s.StopMinutes)
	}
}
