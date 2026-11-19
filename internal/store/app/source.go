package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/store"
)

// Source implements store.Source over an engine: Read as DB.Read, with no
// bootstrap behind it.
type Source struct {
	engine Engine
	maxTx  time.Duration
}

var _ store.Source = (*Source)(nil)

// NewSource reads through e; every Read is bounded by maxTx.
func NewSource(e Engine, maxTx time.Duration) *Source { return &Source{engine: e, maxTx: maxTx} }

func (s *Source) Read(ctx context.Context, fn func(ctx context.Context, s store.Snapshot) error) error {
	if marked(ctx) {
		return store.ErrNestedTx
	}
	ctx, cancel := context.WithTimeout(ctx, s.maxTx)
	defer cancel()
	ctx = context.WithValue(ctx, txMark{}, true)
	etx, err := s.engine.BeginRead(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = etx.Rollback() }()
	return fn(ctx, &tx{ctx: ctx, etx: etx})
}

func (s *Source) Engine() store.Engine { return s.engine.Engine() }

func (s *Source) Close() error { return s.engine.Close() }
