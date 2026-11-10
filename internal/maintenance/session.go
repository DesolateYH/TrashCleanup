package maintenance

import (
	"sync"
	"time"
)

type sessionModule struct {
	items     map[string]Item
	expiresAt time.Time
}

// Session keeps the latest scan result for each module and limits which items
// may be selected for execution.
type Session struct {
	mu      sync.Mutex
	ttl     time.Duration
	now     func() time.Time
	modules map[string]sessionModule
}

func NewSession(ttl time.Duration, now func() time.Time) *Session {
	return &Session{
		ttl:     ttl,
		now:     now,
		modules: make(map[string]sessionModule),
	}
}

// Put replaces the previous scan result for moduleID.
func (s *Session) Put(moduleID string, items []Item) {
	s.mu.Lock()
	defer s.mu.Unlock()

	byID := make(map[string]Item, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	s.modules[moduleID] = sessionModule{
		items:     byID,
		expiresAt: s.now().Add(s.ttl),
	}
}

// Get returns the item recorded for moduleID, if it exists.
func (s *Session) Get(moduleID, itemID string) (Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	module, ok := s.modules[moduleID]
	if !ok {
		return Item{}, false
	}
	item, ok := module.items[itemID]
	return item, ok
}

// Allows reports whether itemID belongs to the unexpired scan result for
// moduleID.
func (s *Session) Allows(moduleID, itemID string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	module, ok := s.modules[moduleID]
	if !ok || !now.Before(module.expiresAt) {
		return false
	}
	_, ok = module.items[itemID]
	return ok
}

// Clear removes the stored scan result for moduleID.
func (s *Session) Clear(moduleID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.modules, moduleID)
}
