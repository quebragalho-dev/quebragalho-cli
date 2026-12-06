package tui

import (
	"container/list"
	"sync"
)

const defaultTranscriptBodyHeightCacheMaxEntries = 512

type transcriptHeightKey struct {
	version string
	kind    transcriptBodyItemKind
	width   int
	gutter  int
	block   string
	row     renderRowKey
}

type transcriptBodyHeightCache struct {
	mu         sync.Mutex
	maxEntries int
	items      map[transcriptHeightKey]*list.Element
	lru        *list.List
}

type transcriptBodyHeightCacheEntry struct {
	key    transcriptHeightKey
	height int
}

func newTranscriptBodyHeightCache(maxEntries int) *transcriptBodyHeightCache {
	return &transcriptBodyHeightCache{
		maxEntries: maxEntries,
		items:      map[transcriptHeightKey]*list.Element{},
		lru:        list.New(),
	}
}

func (c *transcriptBodyHeightCache) get(key transcriptHeightKey) (int, bool) {
	if c == nil || key.version == "" {
		return 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	element, ok := c.items[key]
	if !ok {
		return 0, false
	}
	c.lru.MoveToFront(element)
	return element.Value.(*transcriptBodyHeightCacheEntry).height, true
}

func (c *transcriptBodyHeightCache) set(key transcriptHeightKey, height int) {
	if c == nil || key.version == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.maxEntries <= 0 {
		return
	}
	if element, ok := c.items[key]; ok {
		element.Value.(*transcriptBodyHeightCacheEntry).height = height
		c.lru.MoveToFront(element)
		return
	}
	c.items[key] = c.lru.PushFront(&transcriptBodyHeightCacheEntry{key: key, height: height})
	for len(c.items) > c.maxEntries {
		element := c.lru.Back()
		if element == nil {
			return
		}
		entry := element.Value.(*transcriptBodyHeightCacheEntry)
		delete(c.items, entry.key)
		c.lru.Remove(element)
	}
}

func (c *transcriptBodyHeightCache) reserve(items int) {
	if c == nil || items <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.maxEntries <= 0 {
		return
	}
	if want := 2 * items; want > c.maxEntries {
		c.maxEntries = want
	}
}

type transcriptSettledLayout struct {
	mu       sync.Mutex
	count    int
	measured bool
	heights  []int
	volatile []int
	spans    []transcriptBodyItemSpan
}

func newTranscriptSettledLayout(count int) *transcriptSettledLayout {
	return &transcriptSettledLayout{count: count}
}

func settledLayoutPrefix(items []transcriptBodyItem) *transcriptSettledLayout {
	if len(items) == 0 {
		return nil
	}
	layout := items[0].settled
	if layout == nil || layout.count <= 0 || len(items) < layout.count || items[layout.count-1].settled != layout {
		return nil
	}
	return layout
}

func (l *transcriptSettledLayout) measure(items []transcriptBodyItem, cache *transcriptBodyHeightCache) []transcriptBodyItemSpan {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.measured {
		l.heights = make([]int, len(items))
		for index, item := range items {
			l.heights[index] = transcriptBodyItemHeight(item, cache)
			if !item.heightCacheStable {
				l.volatile = append(l.volatile, index)
			}
		}
		l.spans = settledLayoutSpans(items, l.heights)
		l.measured = true
		return l.spans
	}
	changed := false
	for _, index := range l.volatile {
		if height := transcriptBodyItemHeight(items[index], cache); height != l.heights[index] {
			l.heights[index] = height
			changed = true
		}
	}
	if changed {
		l.spans = settledLayoutSpans(items, l.heights)
	}
	return l.spans
}

type transcriptDetailedSnapshot struct {
	mu      sync.Mutex
	built   bool
	version int
	width   int
	items   []transcriptBodyItem
}

func (s *transcriptDetailedSnapshot) load(version int, width int) ([]transcriptBodyItem, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.built || s.version != version || s.width != width {
		return nil, false
	}
	return s.items[:len(s.items):len(s.items)], true
}

func (s *transcriptDetailedSnapshot) store(items []transcriptBodyItem, version int, width int) []transcriptBodyItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.built || s.version != version || s.width != width {
		stored := make([]transcriptBodyItem, len(items))
		copy(stored, items)
		layout := newTranscriptSettledLayout(len(stored))
		for index := range stored {
			stored[index].settled = layout
		}
		s.items = stored
		s.version = version
		s.width = width
		s.built = true
	}
	return s.items[:len(s.items):len(s.items)]
}

func settledLayoutSpans(items []transcriptBodyItem, heights []int) []transcriptBodyItemSpan {
	spans := make([]transcriptBodyItemSpan, len(items))
	startY := 0
	for index, item := range items {
		spans[index] = transcriptBodyItemSpan{
			kind:     item.kind,
			rowIndex: item.rowIndex,
			startY:   startY,
			height:   heights[index],
		}
		startY += heights[index]
	}
	return spans
}
