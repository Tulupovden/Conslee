package proxy

import (
	"strings"
	"sync"
)

// Service registry

type ServiceRegistry struct {
	mu     sync.RWMutex
	byHost map[string]*ServiceState
	byName map[string]*ServiceState
}

func NewRegistry() *ServiceRegistry {
	return &ServiceRegistry{
		byHost: map[string]*ServiceState{},
		byName: map[string]*ServiceState{},
	}
}

func (r *ServiceRegistry) Add(host string, s *ServiceState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if host != "" {
		r.byHost[host] = s
	}
	r.byName[s.Config.Name] = s
}

// UpdateHost re-points the host→service mapping. The caller must have already
// written ServiceState.Config.Host under the service lock.
func (r *ServiceRegistry) UpdateHost(s *ServiceState, newHost string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for h, st := range r.byHost {
		if st == s {
			delete(r.byHost, h)
		}
	}
	if newHost != "" {
		r.byHost[newHost] = s
	}
}

func (r *ServiceRegistry) DelByName(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.byName[name]; ok {
		for h, st := range r.byHost {
			if st == s {
				delete(r.byHost, h)
			}
		}
		delete(r.byName, name)
	}
}

func (r *ServiceRegistry) GetByHost(host string) (*ServiceState, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.byHost[host]
	return s, ok
}

func (r *ServiceRegistry) GetByName(name string) (*ServiceState, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.byName[name]
	return s, ok
}

func (r *ServiceRegistry) All() []*ServiceState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*ServiceState, 0, len(r.byName))
	for _, s := range r.byName {
		out = append(out, s)
	}
	return out
}

func (r *ServiceRegistry) FindContainerConflict(containers []string, excludeService string) (svcName, containerName string) {
	if len(containers) == 0 {
		return "", ""
	}
	set := map[string]struct{}{}
	for _, n := range containers {
		n = strings.TrimSpace(n)
		if n != "" {
			set[n] = struct{}{}
		}
	}

	for _, svc := range r.All() {
		snap := svc.snapshot()
		if snap.Config.Name == excludeService {
			continue
		}
		for _, ex := range snap.Config.Containers {
			if _, ok := set[ex]; ok {
				return snap.Config.Name, ex
			}
		}
		if snap.Config.ContainerName != "" {
			if _, ok := set[snap.Config.ContainerName]; ok {
				return snap.Config.Name, snap.Config.ContainerName
			}
		}
	}
	return "", ""
}
