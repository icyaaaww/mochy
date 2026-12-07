package app

import (
	"bytes"
	"container/list"
	"sync"
)

// inlineCacheMaxBytes caps the in-process LRU of fitted inline images so
// multi-turn conversations avoid re-decoding large historical images every
// round while keeping memory bounded.
const inlineCacheMaxBytes int64 = 64 << 20

type inlineCacheKey struct {
	key       string
	maxBytes  int64
	pureImage bool
}

type inlineCacheEntry struct {
	k    inlineCacheKey
	data []byte
	mime string
}

type inlineCache struct {
	mu    sync.Mutex
	limit int64
	used  int64
	order *list.List
	items map[inlineCacheKey]*list.Element
}

func newInlineCache(limit int64) *inlineCache {
	return &inlineCache{
		limit: limit,
		order: list.New(),
		items: make(map[inlineCacheKey]*list.Element),
	}
}

func (c *inlineCache) get(k inlineCacheKey) ([]byte, string, bool) {
	if c == nil {
		return nil, "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[k]
	if !ok {
		return nil, "", false
	}
	c.order.MoveToFront(el)
	e := el.Value.(*inlineCacheEntry)
	return e.data, e.mime, true
}

func (c *inlineCache) put(k inlineCacheKey, data []byte, mime string) {
	if c == nil || c.limit <= 0 {
		return
	}
	sz := int64(len(data))
	if sz <= 0 || sz > c.limit {
		return
	}
	if cap(data) > len(data) {
		data = bytes.Clone(data)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[k]; ok {
		e := el.Value.(*inlineCacheEntry)
		c.used -= int64(len(e.data))
		e.data, e.mime = data, mime
		c.used += sz
		c.order.MoveToFront(el)
	} else {
		el := c.order.PushFront(&inlineCacheEntry{k: k, data: data, mime: mime})
		c.items[k] = el
		c.used += sz
	}
	for c.used > c.limit {
		back := c.order.Back()
		if back == nil {
			break
		}
		e := back.Value.(*inlineCacheEntry)
		c.order.Remove(back)
		delete(c.items, e.k)
		c.used -= int64(len(e.data))
	}
}
