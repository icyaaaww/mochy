package execenv

import (
	"context"
	"errors"
	"github.com/mochyai/mochy/internal/machine/proto"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// previewStream sends only a port and a connection id. The device owns the
// destination address. Reads and writes are independent so upgrades and
// long-lived responses work without buffering a complete HTTP message.
type previewStream struct {
	p      *Provider
	h      handle
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	stop   sync.Once
}

func (s *previewStream) call(ctx context.Context, req proto.PreviewRequest, out any) error {
	req.ID = s.id
	return s.p.call(ctx, s.h, string(domain.OpPreview), req, out, 15*time.Second)
}
func (p *Provider) dialPaired(ctx context.Context, h handle, port uint16) (net.Conn, error) {
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s := &previewStream{p: p, h: h, id: kernel.RandomHex(16), ctx: lifetime, cancel: cancel}
	if err := s.call(ctx, proto.PreviewRequest{Action: "open", Port: port}, nil); err != nil {
		cancel()
		return nil, err
	}
	// Pipe supplies the standard deadline and close semantics to the HTTP
	// transport. Either direction finishing tears down both device calls.
	front, back := net.Pipe()
	go s.pump(back, back, s)
	go s.pump(back, s, back)
	return front, nil
}
func (s *previewStream) pump(pipe net.Conn, dst io.Writer, src io.Reader) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("machine preview stream panic", "error", r)
		}
		s.stop.Do(func() {
			s.cancel()
			if err := pipe.Close(); err != nil {
				slog.Debug("close preview pipe", "error", err)
			}
			ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
			defer cancel()
			if err := s.call(ctx, proto.PreviewRequest{Action: "close"}, nil); err != nil {
				slog.Debug("close device preview", "error", err)
			}
		})
	}()
	if _, err := io.Copy(dst, src); err != nil && !errors.Is(err, io.ErrClosedPipe) && s.ctx.Err() == nil {
		slog.Debug("preview relay ended", "error", err)
	}
}
func (s *previewStream) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	for {
		var res proto.PreviewReadResult
		if err := s.call(s.ctx, proto.PreviewRequest{Action: "read", Size: len(b)}, &res); err != nil {
			return 0, err
		}
		if len(res.Data) > len(b) {
			return 0, io.ErrShortBuffer
		}
		if len(res.Data) > 0 {
			return copy(b, res.Data), nil
		}
		if res.EOF {
			return 0, io.EOF
		}
	}
}
func (s *previewStream) Write(b []byte) (int, error) {
	if err := s.call(s.ctx, proto.PreviewRequest{Action: "write", Data: b}, nil); err != nil {
		return 0, err
	}
	return len(b), nil
}
