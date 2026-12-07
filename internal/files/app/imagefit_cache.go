package app

import (
	"bytes"
	"container/list"
	"sync"

	"github.com/mochyai/mochy/internal/files/domain"
)

// inlineCacheMaxBytes caps the in-process LRU of fitted inline images so
// multi-turn conversations avoid re-decoding large historical images every
// round while keeping memory bounded.
const (
	inlineCacheMaxBytes int64 = 64 << 20
	inlineCacheErrCost  int64 = 128
)

type inlineCacheKey struct {
	key       string
	maxBytes  int64
	pureImage bool
}

type inlineCacheEntry struct {
	k    inlineCacheKey
	img  FittedImage
	err  error
	cost int64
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

func (c *inlineCache) get(k inlineCacheKey) (FittedImage, error, bool) {
	if c == nil {
		return FittedImage{}, nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[k]
	if !ok {
		return FittedImage{}, nil, false
	}
	c.order.MoveToFront(el)
	e := el.Value.(*inlineCacheEntry)
	return e.img, e.err, true
}

func (c *inlineCache) put(k inlineCacheKey, img FittedImage) {
	if c == nil || c.limit <= 0 {
		return
	}
	sz := int64(len(img.Data))
	if sz <= 0 || sz > c.limit {
		return
	}
	if cap(img.Data) > len(img.Data) {
		img.Data = bytes.Clone(img.Data)
	}
	c.store(inlineCacheEntry{k: k, img: img, cost: sz})
}

func (c *inlineCache) putErr(k inlineCacheKey, err error) {
	if c == nil || c.limit <= 0 || !domain.IsFitLimitError(err) {
		return
	}
	c.store(inlineCacheEntry{k: k, err: err, cost: inlineCacheErrCost})
}

func (c *inlineCache) store(next inlineCacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[next.k]; ok {
		e := el.Value.(*inlineCacheEntry)
		c.used -= e.cost
		*e = next
		c.used += next.cost
		c.order.MoveToFront(el)
	} else {
		e := next
		el := c.order.PushFront(&e)
		c.items[next.k] = el
		c.used += next.cost
	}
	for c.used > c.limit {
		back := c.order.Back()
		if back == nil {
			break
		}
		e := back.Value.(*inlineCacheEntry)
		c.order.Remove(back)
		delete(c.items, e.k)
		c.used -= e.cost
	}
}
