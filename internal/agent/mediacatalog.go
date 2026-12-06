package agent

import "sync"

type MediaCatalog struct {
	mu     sync.Mutex
	models []MediaModel
}

func NewMediaCatalog() *MediaCatalog {
	return &MediaCatalog{}
}

func (c *MediaCatalog) Publish(models []MediaModel) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.models != nil {
		return
	}
	c.models = models
}

func (c *MediaCatalog) Models() []MediaModel {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.models
}
