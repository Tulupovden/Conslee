package proxy

import (
	"context"
	"log"
	"time"

	"conslee/internal/config"
)

// Scheduler

func (c *Conslee) StartIdleReaper(ctx context.Context, interval time.Duration) {
	// Reaping and scheduling run on their own tickers: stopping a container can
	// take up to the Docker stop grace period (10s by default, and long-lived
	// services often ignore SIGTERM), and a scheduled start must not wait for
	// that to finish.
	idleTicker := time.NewTicker(interval)
	go func() {
		for {
			select {
			case <-idleTicker.C:
				c.reapIdle(ctx)
			case <-ctx.Done():
				idleTicker.Stop()
				return
			}
		}
	}()

	scheduleTicker := time.NewTicker(interval)
	go func() {
		for {
			select {
			case <-scheduleTicker.C:
				c.runSchedule(ctx)
			case <-ctx.Done():
				scheduleTicker.Stop()
				return
			}
		}
	}()
}

func (c *Conslee) reapIdle(ctx context.Context) {
	now := time.Now()
	for _, svc := range c.reg.All() {
		// Work on a snapshot: the API can change the service while we run.
		snap := svc.snapshot()

		if snap.Config.Disabled {
			continue
		}
		if snap.Config.IdleTimeout <= 0 {
			continue
		}
		idle := now.Sub(snap.LastActivity)
		if idle < snap.Config.IdleTimeout {
			continue
		}

		// Never stop a container under a live request — a web desktop or an
		// editor session can be open for hours without generating new requests.
		if snap.HasActiveRequests() {
			continue
		}

		// A service that must be up because of its schedule window is not
		// idle, no matter how long ago the last request was.
		if snap.Schedule != nil && snap.ShouldBeUp(now) {
			continue
		}

		names := containerNames(snap.Config)

		for _, name := range names {
			st, err := c.rt.Inspect(ctx, name)
			if err != nil {
				log.Printf("inspect %s in reapIdle: %v", name, err)
				continue
			}
			if !st.Running {
				continue
			}
			log.Printf("stopping container %s for service %s (idle %v > %v)", name, snap.Config.Name, idle, snap.Config.IdleTimeout)
			if err := c.rt.Stop(ctx, name, 0); err != nil {
				log.Printf("stop %s error: %v", name, err)
			}
		}
	}
}

func (c *Conslee) runSchedule(ctx context.Context) {
	now := time.Now()
	for _, svc := range c.reg.All() {
		snap := svc.snapshot()

		if snap.Config.Disabled {
			continue
		}
		if snap.Schedule == nil {
			continue
		}
		if !snap.ShouldBeUp(now) {
			if snap.Schedule.Mode == ModeScheduleOnly && !snap.HasActiveRequests() {
				for _, name := range containerNames(snap.Config) {
					_ = c.rt.Stop(ctx, name, 0)
				}
			}
			continue
		}

		if snap.Schedule.Mode == ModeScheduleOnly || snap.Schedule.Mode == ModeBoth {
			s := svc
			go func() {
				if err := ensureRunning(ctx, c.rt, s); err != nil {
					log.Printf("scheduled start error for %s: %v", s.snapshot().Config.Name, err)
				}
			}()
		}
	}
}

// containerNames returns the containers a service is responsible for.
func containerNames(cfg config.ServiceConfig) []string {
	names := append([]string(nil), cfg.Containers...)
	if len(names) == 0 && cfg.ContainerName != "" {
		names = []string{cfg.ContainerName}
	}
	return names
}
