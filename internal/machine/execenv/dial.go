package execenv

import (
	"context"
	"errors"
	"fmt"
	"net"
	"runtime"
	"strconv"
	"syscall"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/machine/domain"
)

var _ execenv.Dialer = (*Provider)(nil)

// DialLoopback always connects on the selected computer. The desktop
// tries 127.0.0.1 first and falls back to [::1] on
// ECONNREFUSED. Paired computers dial through the existing device link.
func (p *Provider) DialLoopback(ctx context.Context, ref execenv.Ref, port uint16) (net.Conn, error) {
	if port == 0 {
		return nil, fmt.Errorf("machine: invalid loopback port 0")
	}
	h, st, err := p.owned(ctx, ref)
	if err != nil {
		return nil, err
	}
	if !domain.SupportsPreview(st.Origin, st.ProtocolVersion, st.Capabilities) {
		return nil, execenv.ErrUnsupported
	}
	if st.Origin != domain.OriginLocal {
		return p.dialPaired(ctx, h, port)
	}
	var d net.Dialer
	portStr := strconv.Itoa(int(port))
	conn, err := d.DialContext(ctx, "tcp4", net.JoinHostPort("127.0.0.1", portStr))
	if err == nil {
		return conn, nil
	}
	if !isConnRefused(err) {
		return nil, err
	}
	return d.DialContext(ctx, "tcp6", net.JoinHostPort("::1", portStr))
}

// wsaeconnrefused is Winsock WSAECONNREFUSED (10061), returned by connectex
// on Windows instead of syscall.ECONNREFUSED.
const wsaeconnrefused = syscall.Errno(10061)

func isConnRefused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) ||
		(runtime.GOOS == "windows" && errors.Is(err, wsaeconnrefused))
}
